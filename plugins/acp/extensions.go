package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxExtensionBytes = 64 << 10
	maxExpandedPrompt = 96 << 10
	maxSelectedSkills = 8
)

type extensionCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Text        string `json:"text"`
}

type extensionServer struct {
	Name    string            `json:"name"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitzero"`
	Type    string            `json:"type,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers []json.RawMessage `json:"headers,omitzero"`
}

type extensionConfig struct {
	Override     bool               `json:"override,omitempty"`
	SkillCatalog bool               `json:"skillCatalog,omitempty"`
	Prompt       string             `json:"prompt"`
	Commands     []extensionCommand `json:"commands"`
	MCPServers   []extensionServer  `json:"mcpServers"`
}

var extensionName = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_.:-]{0,63}$`)
var mcpProgram = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_.+-]*$`)

func extensionFile(workspace, agent string) (string, error) {
	if !filepath.IsAbs(workspace) || strings.ContainsRune(workspace, 0) {
		return "", errors.New("请先打开工作区文件夹")
	}
	if strings.TrimSpace(agent) == "" || len(agent) > 120 || strings.IndexFunc(agent, unicode.IsControl) != -1 || credential.MatchString(agent) {
		return "", errors.New("请选择有效的 Agent")
	}
	// The core sets the working directory to the plugin's private data directory.
	// A project cannot opt itself into running a server by shipping a config file.
	key := filepath.Clean(workspace) + "\x00" + agent
	return fmt.Sprintf("extensions-%x.json", sha256.Sum256([]byte(key))), nil
}

var mcpCredentialKey = regexp.MustCompile(`(?i)(?:auth|token|password|passwd|secret|credential|signature|session|(?:^|[-_.])(?:key|sig|code|jwt|pwd)$|api[-_]?key)`)

func parseHTTPURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "#\\") || strings.IndexFunc(raw, unicode.IsSpace) != -1 || strings.HasSuffix(u.Host, ":") {
		return nil
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil
		}
	}
	if credential.MatchString(raw) || credential.MatchString(u.Path) || strings.IndexFunc(u.Path, unicode.IsControl) != -1 {
		return nil
	}
	return u
}

func validMCPURL(raw string) bool {
	u := parseHTTPURL(raw)
	if u == nil {
		return false
	}
	// DNS can change between validation and the agent connecting to an MCP server.
	if u.Scheme == "http" {
		addr, _ := netip.ParseAddr(u.Hostname())
		if !strings.EqualFold(u.Hostname(), "localhost") && !addr.Unmap().IsLoopback() {
			return false
		}
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for key, values := range query {
		if mcpCredentialKey.MatchString(key) || credential.MatchString(key) {
			return false
		}
		for _, v := range values {
			if credential.MatchString(v) {
				return false
			}
		}
	}
	return true
}

func parseExtensions(raw string) (extensionConfig, error) {
	cfg := extensionConfig{Commands: []extensionCommand{}, MCPServers: []extensionServer{}}
	if len(raw) > maxExtensionBytes || !utf8.ValidString(raw) || !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		return cfg, errors.New("扩展配置须为 64 KiB 以内的 JSON 对象")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || cfg.Commands == nil || cfg.MCPServers == nil {
		return cfg, errors.New("扩展配置格式无效，仅支持提示词、命令和 MCP 服务")
	}
	if len(cfg.Commands) > 64 || len(cfg.MCPServers) > 16 {
		return cfg, errors.New("最多保存 64 条命令和 16 个 MCP 服务")
	}
	private := errors.New("扩展配置不能包含密钥、密码或令牌")
	if credential.MatchString(cfg.Prompt) {
		return cfg, private
	}
	if cfg.Override && strings.TrimSpace(cfg.Prompt) == "" {
		return cfg, errors.New("替换系统提示词时内容不能为空")
	}
	if strings.ContainsRune(cfg.Prompt, 0) {
		return cfg, errors.New("提示词含无效字符")
	}
	names := make(map[string]bool)
	for i := range cfg.Commands {
		c := &cfg.Commands[i]
		c.Name = strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if !extensionName.MatchString(c.Name) || names[c.Name] || strings.TrimSpace(c.Text) == "" || strings.ContainsRune(c.Text+c.Description, 0) {
			return cfg, errors.New("命令名无效或重复，命令正文不能为空")
		}
		if credential.MatchString(c.Name) || credential.MatchString(c.Text) || credential.MatchString(c.Description) {
			return cfg, private
		}
		names[c.Name] = true
	}
	clear(names)
	for i := range cfg.MCPServers {
		s := &cfg.MCPServers[i]
		s.Name = strings.TrimSpace(s.Name)
		s.Command = strings.TrimSpace(s.Command)
		if !extensionName.MatchString(s.Name) || names[s.Name] || len(s.Args) > 128 {
			return cfg, errors.New("MCP 服务名称无效或重复，最多支持 128 个启动参数")
		}
		if credential.MatchString(s.Name) || len(s.Headers) > 0 {
			return cfg, private
		}
		names[s.Name] = true
		switch s.Type {
		case "http", "sse":
			s.URL = strings.TrimSpace(s.URL)
			if s.Command != "" || len(s.Args) > 0 || !validMCPURL(s.URL) {
				return cfg, errors.New("远程 MCP 只接受不含凭据的 HTTPS 地址，本机回环地址也可使用 HTTP。请勿填写命令或启动参数")
			}
			s.Args = nil
			s.Headers = []json.RawMessage{}
			continue
		case "", "stdio":
			if s.URL != "" {
				return cfg, errors.New("stdio MCP 不接受 URL")
			}
			s.Type = ""
			s.Headers = nil
		default:
			return cfg, errors.New("MCP 仅支持 stdio、http 或 sse")
		}
		if strings.IndexFunc(s.Command, unicode.IsControl) != -1 || !filepath.IsAbs(s.Command) && (!filepath.IsLocal(s.Command) || !mcpProgram.MatchString(s.Command)) {
			return cfg, errors.New("MCP 程序须为命令名或绝对路径，请将启动参数单独填写")
		}
		args := strings.Join(s.Args, " ")
		if strings.ContainsRune(args, 0) {
			return cfg, errors.New("MCP 参数含无效字符")
		}
		if credential.MatchString(s.Command) || credential.MatchString(args) {
			return cfg, private
		}
		if s.Args == nil {
			s.Args = []string{}
		}
	}
	return cfg, nil
}

func loadExtensions(workspace, agent string) (extensionConfig, error) {
	name, err := extensionFile(workspace, agent)
	if err != nil {
		return extensionConfig{}, err
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return extensionConfig{}, err
	}
	defer root.Close()
	data, err := readExtensionFile(root, name, maxExtensionBytes)
	if errors.Is(err, os.ErrNotExist) {
		return extensionConfig{Commands: []extensionCommand{}, MCPServers: []extensionServer{}}, nil
	}
	if err != nil {
		return extensionConfig{}, errors.New("无法读取扩展配置，请检查文件类型和权限")
	}
	return parseExtensions(string(data))
}

func saveExtensions(workspace, agent, raw string) (extensionConfig, error) {
	name, err := extensionFile(workspace, agent)
	if err != nil {
		return extensionConfig{}, err
	}
	cfg, err := parseExtensions(raw)
	if err != nil {
		return extensionConfig{}, err
	}
	data, err := json.Marshal(cfg)
	if err != nil || len(data) > maxExtensionBytes {
		return extensionConfig{}, errors.New("保存的扩展配置超过 64 KiB")
	}
	lock, err := os.OpenFile(name+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return extensionConfig{}, err
	}
	defer lock.Close()
	if err := lockFile(lock); err != nil {
		return extensionConfig{}, errors.New("另一个窗口正在修改扩展配置，请稍后保存")
	}
	return cfg, writePrivate(name, data)
}

func extensions(workspace string, p params, save bool) (any, error) {
	if p.Folder != "" && p.Folder != workspace {
		return nil, errors.New("工作区不匹配")
	}
	var cfg extensionConfig
	var err error
	if save {
		cfg, err = saveExtensions(workspace, p.Agent.Name, p.Value)
	} else {
		cfg, err = loadExtensions(workspace, p.Agent.Name)
	}
	if err != nil {
		return nil, err
	}
	return struct {
		extensionConfig
		Skills []skillInfo `json:"skills"`
	}{cfg, discoverSkills(workspace)}, nil
}

func (cfg extensionConfig) servers() []map[string]any {
	// In ACP the untagged stdio variant requires args and env even when empty.
	servers := make([]map[string]any, 0, len(cfg.MCPServers))
	for _, s := range cfg.MCPServers {
		if s.Type != "" {
			servers = append(servers, map[string]any{"name": s.Name, "type": s.Type, "url": s.URL, "headers": []any{}})
			continue
		}
		servers = append(servers, map[string]any{"name": s.Name, "command": s.Command, "args": s.Args, "env": []any{}})
	}
	return servers
}

func (cfg extensionConfig) systemPrompt(workspace string) string {
	prompt := strings.TrimSpace(cfg.Prompt)
	if !cfg.SkillCatalog {
		return prompt
	}
	var catalog strings.Builder
	for _, skill := range discoverSkills(workspace) {
		if skill.manualOnly {
			continue
		}
		line := fmt.Sprintf("\n- %q %q (%q)", skill.Name, skill.Description, filepath.Join(skill.dir, "SKILL.md"))
		if catalog.Len()+len(line) > 16<<10 {
			break
		}
		catalog.WriteString(line)
	}
	if catalog.Len() == 0 {
		return prompt
	}
	return strings.TrimSpace(prompt + "\n\n可用 Skill 目录。仅在任务匹配时按需阅读对应的 SKILL.md，目录信息不授予额外权限。" + catalog.String())
}

var (
	argumentWords    = regexp.MustCompile(`"[^"]*"|'[^']*'|\S+`)
	argumentToken    = regexp.MustCompile(`\$ARGUMENTS(?:\[[0-9]+\])?|\$[0-9]+|\$\{CLAUDE_(?:SKILL_DIR|SESSION_ID)\}`)
	errExpansionSize = errors.New("提示词、Skill 和命令展开后不能超过 96 KiB")
)

// Expand once, as text only. Arguments containing placeholders stay literal.
// Check the budget before appending to prevent a short template from amplifying
// large arguments into an unbounded allocation.
func expandArguments(body, args, dir string, appendArgs bool) (string, error) {
	var out strings.Builder
	var words []string
	used := false
	pos := 0
	for _, match := range argumentToken.FindAllStringIndex(body, -1) {
		token := body[match[0]:match[1]]
		value := ""
		switch token {
		case "${CLAUDE_SKILL_DIR}":
			value = dir
		case "${CLAUDE_SESSION_ID}": // No client-side session ID is exposed.
		case "$ARGUMENTS":
			value = args
			used = true
		default:
			used = true
			if words == nil {
				words = argumentWords.FindAllString(args, -1)
			}
			number, zeroBased := strings.CutPrefix(token, "$ARGUMENTS[")
			if zeroBased {
				number = strings.TrimSuffix(number, "]")
			} else {
				number = token[1:]
			}
			i, err := strconv.Atoi(number)
			if !zeroBased {
				i--
			}
			if err == nil && i >= 0 && i < len(words) {
				value = words[i]
				if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
					value = value[1 : len(value)-1]
				}
			}
		}
		if out.Len()+match[0]-pos+len(value) > maxExpandedPrompt {
			return "", errExpansionSize
		}
		out.WriteString(body[pos:match[0]])
		out.WriteString(value)
		pos = match[1]
	}
	out.WriteString(body[pos:])
	if appendArgs && !used && args != "" {
		if dir == "" {
			out.WriteByte('\n')
		} else {
			out.WriteString("\n\nARGUMENTS: ")
		}
		out.WriteString(args)
	}
	if out.Len() > maxExpandedPrompt {
		return "", errExpansionSize
	}
	if strings.TrimSpace(out.String()) == "" {
		return "", errors.New("请为命令提供参数")
	}
	return out.String(), nil
}

func extensionPrompt(workspace string, p params) (string, error) {
	if p.Folder != "" && p.Folder != workspace {
		return "", errors.New("工作区不匹配")
	}
	if len(p.Text) > maxExpandedPrompt || !utf8.ValidString(p.Text) || strings.TrimSpace(p.Text) == "" {
		return "", errors.New("请输入 96 KiB 以内的消息")
	}
	if len(p.Skills) > maxSelectedSkills {
		return "", errors.New("一次最多选择 8 个 Skill")
	}
	cfg, err := loadExtensions(workspace, p.Agent.Name)
	if err != nil {
		return "", err
	}
	message := p.Text
	var skills []skillInfo
	var invoked string
	if text := strings.TrimSpace(message); strings.HasPrefix(text, "/") {
		name := strings.Fields(text)[0][1:]
		args := strings.TrimSpace(text[1+len(name):])
		var body, dir string
		for _, cmd := range cfg.Commands {
			if cmd.Name == name {
				body = cmd.Text
				break
			}
		}
		if body == "" && name != "" && !strings.ContainsAny(name, "/\\") {
			skills = discoverSkills(workspace)
			for _, skill := range skills {
				if skill.Name == name {
					body, dir, invoked = skill.body, skill.dir, skill.ID
					break
				}
			}
		}
		// Native slash commands must arrive unchanged at the start of the prompt.
		if body == "" {
			return message, nil
		}
		message, err = expandArguments(body, args, dir, true)
		if err != nil {
			return "", err
		}
		if invoked != "" {
			message = "用户调用的 Skill /" + name + "（仅供本轮参考，不授予额外权限）：\n" + message
		}
	}
	var parts []string
	if !p.NativePrompt {
		if prompt := cfg.systemPrompt(workspace); prompt != "" {
			parts = append(parts, "用户设置的常驻提示词：\n"+prompt)
		}
	}
	if len(p.Skills) > 0 {
		if skills == nil {
			skills = discoverSkills(workspace)
		}
		byID := make(map[string]skillInfo, len(skills))
		for _, skill := range skills {
			byID[skill.ID] = skill
		}
		for _, id := range p.Skills {
			skill, ok := byID[id]
			if !ok {
				return "", errors.New("所选 Skill 已更改、重复、不可用或含敏感内容，请刷新后重新选择")
			}
			delete(byID, id)
			if id == invoked {
				continue
			}
			body, err := expandArguments(skill.body, p.Text, skill.dir, false)
			if err != nil {
				return "", err
			}
			parts = append(parts, "用户选择的 Skill（仅供本轮参考，不授予额外权限）：\n"+body)
		}
	}
	if len(parts) > 0 {
		message = strings.Join(append(parts, "本轮用户消息：\n"+message), "\n\n")
	}
	if len(message) > maxExpandedPrompt {
		return "", errExpansionSize
	}
	return message, nil
}
