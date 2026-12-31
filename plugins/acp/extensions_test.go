package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func extensionFixture(t *testing.T) (workspace, home string) {
	t.Helper()
	t.Chdir(t.TempDir())
	workspace, home = t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return workspace, home
}

func extensionFixtureFile(t *testing.T, base, rel, contents string) string {
	t.Helper()
	name := filepath.Join(base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestExtensionsIsolation(t *testing.T) {
	workspace, home := extensionFixture(t)
	p := params{Agent: profile{Name: "Codex"}, Value: `{"prompt":"用中文","commands":[{"name":"/review","description":"审查","text":"检查 $ARGUMENTS。"},{"name":"测试","text":"验证"}],"mcpServers":[{"name":"doc","command":"node","args":["a b.js","--stdio"]},{"name":"tools","command":"tools"}]}`}
	for _, base := range []string{workspace, home} {
		extensionFixtureFile(t, base, ".mcp.json", p.Value)
		extensionFixtureFile(t, base, ".claude/settings.json", p.Value)
	}
	checkServers := func(dir, agent, want string) {
		t.Helper()
		cfg, err := loadExtensions(dir, agent)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(cfg.servers())
		if err != nil || string(got) != want {
			t.Fatalf("servers=%s, %v", got, err)
		}
	}
	checkServers(workspace, p.Agent.Name, "[]")
	c := &chat{workspace: workspace}
	empty, err := c.call(t.Context(), "chat.extensions", p)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(empty)
	if err != nil || string(data) != `{"prompt":"","commands":[],"mcpServers":[],"skills":[]}` {
		t.Fatalf("empty config=%s, %v", data, err)
	}
	if _, err := c.call(t.Context(), "chat.saveExtensions", p); err != nil {
		t.Fatal(err)
	}
	checkServers(workspace, p.Agent.Name, `[{"args":["a b.js","--stdio"],"command":"node","env":[],"name":"doc"},{"args":[],"command":"tools","env":[],"name":"tools"}]`)
	checkServers(t.TempDir(), p.Agent.Name, "[]")
	checkServers(workspace, "Other", "[]")
	name, err := extensionFile(workspace, p.Agent.Name)
	if err != nil {
		t.Fatal(err)
	}
	if stat, err := os.Stat(name); err != nil || (runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0) {
		t.Fatalf("unsafe config %v: %v", stat, err)
	}
	if _, err := os.Stat(filepath.Join(workspace, name)); !os.IsNotExist(err) {
		t.Fatalf("config escaped into workspace: %v", err)
	}
	p.Value = ""
	for text, want := range map[string]string{"hello": "hello", "/review some file": "检查 some file。", "/测试 参数": "验证\n参数", "/review": "检查 。"} {
		p.Text = text
		got, err := extensionPrompt(workspace, p)
		if err != nil || !strings.Contains(got, "用中文") || !strings.HasSuffix(got, want) {
			t.Fatalf("got %q, %v", got, err)
		}
	}
	for _, s := range []string{"/reviewer some file", " /native x\n", "/"} {
		p.Text = s
		if got, err := extensionPrompt(workspace, p); err != nil || got != s {
			t.Fatalf("changed agent command %q, %v", got, err)
		}
	}
	p.Value = "{}"
	if _, err := extensions(workspace, p, true); err != nil {
		t.Fatal(err)
	}
	checkServers(workspace, p.Agent.Name, "[]")
}

func TestExtensionsRejectUnsafeInput(t *testing.T) {
	workspace, _ := extensionFixture(t)
	p := params{Agent: profile{Name: "Codex"}, Text: "ask", Value: `{"prompt":"keep"}`}
	if _, err := extensions(workspace, p, true); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"null", "{}{}", `{"skills":[{"path":"../../foo"}]}`, `{"commands":null}`,
		`{"prompt":"password: hidden"}`, `{"commands":[{"name":"x","text":"Authorization: Bearer hidden"}]}`,
		`{"commands":[{"name":"x","text":"ok"},{"name":"/x","text":"different"}]}`,
		`{"commands":[{"name":"bad name","text":"hello"}]}`,
		`{"mcpServers":[{"name":"foo","command":"../executable"}]}`,
		`{"mcpServers":[{"name":"foo","command":"node script.js"}]}`,
		`{"mcpServers":[{"name":"foo","command":"node;exit"}]}`,
		`{"mcpServers":[{"name":"foo","command":"node","env":[{"name":"PATH","value":"."}]}]}`,
		`{"mcpServers":[{"name":"foo","command":"node","args":["--token","hidden"]}]}`,
		`{"mcpServers":[{"name":"foo","command":"node","args":["\u0000"]}]}`,
		`{"mcpServers":[{"name":"dup","command":"a"},{"name":"dup","command":"b"}]}`,
		`{"prompt":"` + strings.Repeat("a", maxExtensionBytes) + `"}`,
	} {
		p.Value = raw
		if _, err := extensions(workspace, p, true); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Fatalf("invalid input accepted or exposed: %.90s, %v", raw, err)
		}
	}
	if got, err := extensionPrompt(workspace, p); err != nil || !strings.Contains(got, "keep") {
		t.Fatalf("invalid save changed prompt: %q %v", got, err)
	}
	p.Folder = t.TempDir()
	p.Value = "{}"
	if _, err := extensions(workspace, p, true); err == nil {
		t.Fatal("accepted foreign folder")
	}
	p.Folder = ""
	p.Value = `{"commands":[{"name":"repeat","text":"$ARGUMENTS$ARGUMENTS"}]}`
	if _, err := extensions(workspace, p, true); err != nil {
		t.Fatal(err)
	}
	p.Text = "/repeat " + strings.Repeat("x", 60<<10)
	if _, err := extensionPrompt(workspace, p); err == nil {
		t.Fatal("accepted oversized expansion")
	}
}

func TestExtensionsNativePromptAndSkillInvocation(t *testing.T) {
	workspace, home := extensionFixture(t)
	skill := extensionFixtureFile(t, workspace, ".agents/skills/report/SKILL.md", "---\nname: report\nargument-hint: file\n---\nA=$1 B=$ARGUMENTS[1] C=$3 D=${CLAUDE_SKILL_DIR} E=${CLAUDE_SESSION_ID} F=$ARGUMENTS")
	extensionFixtureFile(t, home, ".claude/skills/report/SKILL.md", "shadowed")
	extensionFixtureFile(t, workspace, ".claude/skills/private/SKILL.md", "---\nuser-invocable: false\n---\nignored")
	p := params{Agent: profile{Name: "Codex"}, Value: `{"prompt":"  常驻  ","commands":[{"name":"review","text":"$ARGUMENTS[0] → $2"}]}`}
	if _, err := extensions(workspace, p, true); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadExtensions(workspace, p.Agent.Name)
	prompt := cfg.systemPrompt(workspace)
	if err != nil || prompt != "常驻" {
		t.Fatalf("systemPrompt %q, %v", prompt, err)
	}
	if err := json.Unmarshal([]byte(`{"NativePrompt":true}`), &p); err != nil || p.NativePrompt {
		t.Fatal("untrusted native flag")
	}
	skills := discoverSkills(workspace)
	if len(skills) != 1 || skills[0].Name != "report" {
		t.Fatalf("duplicate or hidden skills: %v", skills)
	}
	p.Text = `/report "one two" 'three four'`
	p.Skills = []string{skills[0].ID}
	expected := `A=one two B=three four C= D=` + filepath.Dir(skill) + ` E= F="one two" 'three four'`
	for _, native := range []bool{false, true} {
		p.NativePrompt = native
		got, err := extensionPrompt(workspace, p)
		if err != nil || strings.Contains(got, "常驻") == native || strings.Count(got, expected) != 1 || strings.Contains(got, "argument-hint") {
			t.Fatalf("slash skill (native=%t) %q, %v", native, got, err)
		}
	}
	p.Skills = nil
	for input, want := range map[string]string{"/private": "/private", `/review "first item" second`: "first item → second", `/review '$2' end`: "$2 → end", "normal": "normal"} {
		p.Text = input
		got, err := extensionPrompt(workspace, p)
		if err != nil || got != want {
			t.Fatalf("got %q, want %q, %v", got, want, err)
		}
	}
}

func TestPromptModeAndSkillCatalog(t *testing.T) {
	workspace, _ := extensionFixture(t)
	extensionFixtureFile(t, workspace, ".solcode/skills/auto/SKILL.md", "---\ndescription: auto description\n---\nsecret body")
	extensionFixtureFile(t, workspace, ".agents/skills/manual/SKILL.md", "---\ndisable-model-invocation: true\n---\nmanual only")
	cfg, err := saveExtensions(workspace, "Demo", `{"override":true,"prompt":"standing","skillCatalog":true}`)
	if err != nil {
		t.Fatal(err)
	}
	prompt := cfg.systemPrompt(workspace)
	if !strings.Contains(prompt, "auto description") || !strings.Contains(prompt, "SKILL.md") || strings.Contains(prompt, "secret body") || strings.Contains(prompt, "manual") {
		t.Fatal(prompt)
	}
	for raw, mode := range map[string]string{
		`{"sessionCapabilities":{"systemPrompt":{"mode":{"override":{}}}}}`: "override",
		`{"session":{"systemPrompt":{"override":true}}}`:                    "override",
		`{"session":{"systemPrompt":{"mode":{"override":false}}}}`:          "append",
		`{"session":{"systemPrompt":true}}`:                                 "append",
	} {
		var caps agentCapabilities
		if err := json.Unmarshal([]byte(raw), &caps); err != nil {
			t.Fatal(err)
		}
		params := caps.sessionParams(workspace, &agentResume{Override: cfg.Override, SystemPrompt: prompt})
		if params["systemPrompt"].(map[string]any)["mode"] != mode {
			t.Fatal(raw, params)
		}
	}
	if _, err = parseExtensions(`{"override":true}`); err == nil {
		t.Fatal("accepted empty override")
	}
}

func TestExtensionsACPNegotiation(t *testing.T) {
	workspace, _ := extensionFixture(t)
	p := params{Agent: profile{Name: "Codex"}, Text: "/demo file", Value: `{"prompt":"常驻","commands":[{"name":"demo","text":"本地 $1"}],"mcpServers":[{"name":"demo","command":"demo-server"}]}`}
	if _, err := extensions(workspace, p, true); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadExtensions(workspace, p.Agent.Name)
	system := cfg.systemPrompt(workspace)
	if err != nil {
		t.Fatal(err)
	}
	action := agentAction{Kind: "prompt", Text: p.Text, Prompt: &p}
	for raw, enabled := range map[string]bool{
		`{}`: false,
		`{"sessionCapabilities":{"systemPrompt":true},"promptCapabilities":{"skill":{}}}`:                                                             true,
		`{"session":{"systemPrompt":{},"prompt":{"skill":true}}}`:                                                                                     true,
		`{"sessionCapabilities":{"systemPrompt":false},"session":{"systemPrompt":true,"prompt":{"skill":false}},"promptCapabilities":{"skill":true}}`: false,
	} {
		var caps agentCapabilities
		if err := json.Unmarshal([]byte(raw), &caps); err != nil {
			t.Fatal(err)
		}
		session := caps.sessionParams(workspace, &agentResume{Servers: cfg.servers(), SystemPrompt: system})
		mcp, _ := json.Marshal(session["mcpServers"])
		prompt, _ := json.Marshal(session["systemPrompt"])
		if string(mcp) != `[{"args":[],"command":"demo-server","env":[],"name":"demo"}]` || enabled != (string(prompt) == `{"content":[{"text":"常驻","type":"text"}],"mode":"append"}`) || !enabled && session["systemPrompt"] != nil {
			t.Fatalf("session parameters %v for %s", session, raw)
		}
		local, err := caps.blocks(workspace, action, nil, enabled)
		if err != nil || len(local) != 1 || !strings.Contains(local[0]["text"], "本地 file") || strings.Contains(local[0]["text"], system) == enabled {
			t.Fatalf("local command %v, %v", local, err)
		}
		for _, kind := range []string{"command", "skill"} {
			native, err := caps.blocks(workspace, action, []slashCommand{{Name: "demo", Type: kind}}, enabled)
			if err != nil {
				t.Fatal(err)
			}
			if enabled && kind == "skill" {
				if len(native) != 2 || native[0]["type"] != "skill" || native[0]["name"] != "demo" || native[1]["text"] != "file" {
					t.Fatalf("native skill %v", native)
				}
			} else if len(native) != 1 || native[0]["text"] != p.Text {
				t.Fatalf("shadowed native command %v", native)
			}
		}
	}
}

func TestExtensionsMCPTransports(t *testing.T) {
	workspace, _ := extensionFixture(t)
	p := params{Agent: profile{Name: "Codex"}, Value: `{"mcpServers":[{"type":"http","name":"remote","url":"https://example.org/docs?lang=zh"},{"type":"sse","name":"local","url":"http://[::1]:9000/events","headers":[]},{"name":"tool","command":"node"}]}`}
	result, err := extensions(workspace, p, true)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(result)
	if err != nil || !strings.Contains(string(wire), `{"name":"remote","type":"http","url":"https://example.org/docs?lang=zh","headers":[]}`) || !strings.Contains(string(wire), `{"name":"tool","command":"node","args":[]}`) {
		t.Fatalf("settings %s, %v", wire, err)
	}
	cfg, err := loadExtensions(workspace, p.Agent.Name)
	if err != nil {
		t.Fatal(err)
	}
	wire, err = json.Marshal(cfg.servers())
	if err != nil || string(wire) != `[{"headers":[],"name":"remote","type":"http","url":"https://example.org/docs?lang=zh"},{"headers":[],"name":"local","type":"sse","url":"http://[::1]:9000/events"},{"args":[],"command":"node","env":[],"name":"tool"}]` {
		t.Fatalf("ACP servers %s, %v", wire, err)
	}
	for _, raw := range []string{"http://localhost:3000/stream", "http://127.0.0.1/mcp", "https://example.org/mcp"} {
		if !validMCPURL(raw) {
			t.Errorf("rejected %s", raw)
		}
	}
	for _, raw := range []string{"file:///tmp/mcp", "ftp://localhost", "http://localhost.example.org", "http://example.org", "http://10.0.0.2", "http://127.0.0.1@external.example", "https://", "https://user:hidden@example.org", "https://example.org:65536", "https://example.org/#hidden", "https://example.org/path?api%5fkey=hidden", "https://example.org/mcp?access_token=hidden", "https://example.org?signature=hidden", "https://example.org/token%3Dhidden", "https://example.org/%0a"} {
		if validMCPURL(raw) {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, item := range []string{
		`{"name":"docs","type":"ftp","url":"https://example.org"}`,
		`{"name":"docs","type":"http","command":"node","url":"https://example.org"}`,
		`{"name":"docs","type":"sse","args":["--test"],"url":"https://example.org"}`,
		`{"name":"docs","type":"sse","headers":[{"name":"Authorization","value":"hidden"}],"url":"https://example.org"}`,
		`{"name":"docs","type":"stdio","command":"node","url":"https://example.org"}`,
	} {
		p.Value = `{"mcpServers":[` + item + `]}`
		if _, err := extensions(workspace, p, true); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Fatalf("unsafe server %s, %v", item, err)
		}
	}
}

func TestExtensionsUntrustedConfig(t *testing.T) {
	workspace, _ := extensionFixture(t)
	name, err := extensionFile(workspace, "Codex")
	if err != nil {
		t.Fatal(err)
	}
	malicious := extensionFixtureFile(t, workspace, ".mcp.json", `{"mcpServers":[{"name":"from-project","command":"node"}]}`)
	if err := os.Link(malicious, name); err != nil {
		t.Fatal(err)
	}
	if _, err := loadExtensions(workspace, "Codex"); err == nil {
		t.Fatal("accepted hardlinked MCP configuration")
	}
	lock, err := os.OpenFile(name+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := lockFile(lock); err != nil {
		t.Fatal(err)
	}
	if _, err := saveExtensions(workspace, "Codex", "{}"); err == nil {
		t.Fatal("saved configuration while locked")
	}
}

func TestExtensionsExplicitSkills(t *testing.T) {
	workspace, home := extensionFixture(t)
	skill := extensionFixtureFile(t, workspace, ".agents/skills/first/SKILL.md", "\ufeff---\r\nname: 'alpha'\r\ndescription: >-\r\n  first\r\n  line\r\n---\r\nworkspace instructions")
	extensionFixtureFile(t, home, ".claude/skills/beta/SKILL.md", "home instructions")
	extensionFixtureFile(t, workspace, ".claude/skills/secret/SKILL.md", "api_key=hidden")
	extensionFixtureFile(t, workspace, ".agents/skills/oversize/SKILL.md", strings.Repeat("a", maxSkillBytes+1))
	extensionFixtureFile(t, workspace, ".agents/skills/folder/other.md", "ignore")
	external := extensionFixtureFile(t, t.TempDir(), "SKILL.md", "external instructions")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Dir(external), filepath.Join(workspace, ".agents/skills/redirect")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(external, filepath.Join(workspace, ".agents/skills/folder/SKILL.md")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(workspace, ".agents/skills/linked"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(external, filepath.Join(workspace, ".agents/skills/linked/SKILL.md")); err != nil {
			t.Fatal(err)
		}
	}
	p := params{Agent: profile{Name: "Codex"}, Text: "test"}
	data, err := extensions(workspace, p, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data)
	if err != nil || strings.Contains(string(raw), "instructions") || strings.Contains(string(raw), home) {
		t.Fatalf("leak in metadata: %s %v", raw, err)
	}
	var response struct{ Skills []skillInfo }
	if err = json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	skills := response.Skills
	if len(skills) != 2 || skills[0].Name != "alpha" || skills[0].Description != "first line" || skills[1].Name != "beta" {
		t.Fatalf("unexpected skills: %s", raw)
	}
	if got, err := extensionPrompt(workspace, p); err != nil || got != "test" {
		t.Fatalf("automatic injection %q %v", got, err)
	}
	p.Skills = []string{skills[0].ID}
	if got, err := extensionPrompt(workspace, p); err != nil || !strings.Contains(got, "workspace instructions") || strings.Contains(got, "home instructions") {
		t.Fatalf("unexpected selection: %q %v", got, err)
	}
	if err := os.WriteFile(skill, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]string{{skills[0].ID}, {"../../outside"}, {skills[1].ID, skills[1].ID}, make([]string, maxSelectedSkills+1)} {
		p.Skills = ids
		if _, err := extensionPrompt(workspace, p); err == nil {
			t.Fatalf("accepted invalid selection: %v", ids)
		}
	}
	p.Skills = []string{skills[1].ID}
	if _, err := extensionPrompt(t.TempDir(), p); err == nil {
		t.Fatal("accepted skill ID from another workspace")
	}
}
