package pages

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aplaresearch/internal/link"
	"aplaresearch/internal/releases"
	"aplaresearch/internal/store"
)

const pluginAssets = "https://github.com/solosw/AplaResearch/releases/latest/download/"
const pluginRootURL = "https://plugins.invalid/root.zip"

func dependencyFixtures(t *testing.T) pluginDownloadFixtures {
	t.Helper()
	files := pluginDownloadFixtures{}
	var index struct {
		Plugins []releases.Plugin `json:"plugins"`
	}
	for _, p := range []releases.Plugin{{ID: "root", Dependencies: []string{"middle", "shared"}}, {ID: "middle", Dependencies: []string{"shared"}}, {ID: "shared"}} {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		f, err := z.Create("plugin.json")
		if err != nil {
			t.Fatal(err)
		}
		p.Name, p.Version, p.Asset = p.ID, "1", p.ID+".zip"
		if err := json.NewEncoder(f).Encode(struct {
			releases.Plugin
			Protocol string
			Colors   map[string]string
		}{p, "theme", map[string]string{"accent": "#123456"}}); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		files[pluginAssets+p.Asset] = buf.Bytes()
		p.SHA256 = fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
		index.Plugins = append(index.Plugins, p)
	}
	files[pluginRootURL] = files[pluginAssets+"root.zip"]
	data, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	files[pluginAssets+"plugins.json"] = data
	orig := http.DefaultTransport
	http.DefaultTransport = files
	t.Cleanup(func() { http.DefaultTransport = orig })
	return files
}

func TestPluginDependencyInstall(t *testing.T) {
	for _, source := range []string{"official", "remote", "drop"} {
		t.Run(source, func(t *testing.T) {
			u := newPluginSourceUI(t)
			files := dependencyFixtures(t)
			u.frame()
			u.click("plugin.install")
			switch source {
			case "official":
				u.click("plugin.source:official")
				u.wait()
				u.click("plugin.release:root")
				u.expect("依赖 · middle, shared")
			case "remote":
				u.m.path.SetText(pluginRootURL)
			case "drop":
				path := filepath.Join(t.TempDir(), "root.zip")
				if err := os.WriteFile(path, files[pluginRootURL], 0600); err != nil {
					t.Fatal(err)
				}
				u.drop(path)
				u.expect("依赖 · middle, shared")
			}
			u.click("plugin.confirm:install:")
			completeOperation(t, u.d)
			u.frame()
			if len(u.d.plugins) != 3 || u.d.pluginModal != nil {
				t.Fatalf("%+v %s", u.d.plugins, u.m.problem)
			}
			for _, p := range u.d.plugins {
				if p.Enabled {
					t.Fatalf("auto-enabled %s", p.ID)
				}
			}
			u.click("plugin.enable:root")
			u.expect("将同时启用", "middle", "shared")
			u.click("plugin.cancel")
			if u.d.busy || installedPlugin(u.d.plugins, "root").Enabled {
				t.Fatal("cancel did not stop enable")
			}
			u.click("plugin.enable:root")
			u.click("plugin.confirm:enable:root")
			completeOperation(t, u.d)
			u.frame()
			for _, p := range u.d.plugins {
				if !p.Enabled {
					t.Fatalf("%s disabled", p.ID)
				}
			}
			u.click("plugin.enable:middle")
			if u.d.busy {
				t.Fatal("disable started despite enabled dependent")
			}
		})
	}
}

func TestPluginDependencyConfirmationAndRepair(t *testing.T) {
	u := newPluginSourceUI(t)
	other, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	install := func(id, version, deps string) {
		t.Helper()
		dir := t.TempDir()
		manifest := fmt.Sprintf(`{"id":%q,"version":%q,"name":%q,"protocol":"theme","colors":{"accent":"#123456"},"dependencies":%s}`, id, version, id, deps)
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := other.Install(dir); err != nil {
			t.Fatal(err)
		}
	}
	install("base", "1", "[]")
	install("extra", "1", "[]")
	install("root", "1", `["base"]`)
	refresh := func() {
		u.d.Refresh()
		completeOperation(t, u.d)
		u.frame()
	}
	refresh()
	u.click("plugin.enable:root")
	u.expect("base · 1")
	install("root", "2", `["base","extra"]`)
	u.click("plugin.confirm:enable:root")
	completeOperation(t, u.d)
	if !strings.Contains(u.d.warning, "重新扫描") || other.Enabled("root") || other.Enabled("base") || other.Enabled("extra") {
		t.Fatal("confirmation applied a different dependency graph", u.d.warning)
	}
	refresh()
	u.click("plugin.enable:root")
	u.expect("extra · 1")
	u.click("plugin.confirm:enable:root")
	completeOperation(t, u.d)
	if !other.Enabled("root") || !other.Enabled("extra") {
		t.Fatal("fresh confirmation failed", u.d.warning)
	}
	if err := os.Rename(filepath.Join(other.Root, "Plugins/base/plugin.json"), filepath.Join(other.Root, "Plugins/base/damaged")); err != nil {
		t.Fatal(err)
	}
	refresh()
	if p := installedPlugin(u.d.plugins, "root"); p.Enabled || !p.DependencyBlocked {
		t.Fatal("expected blocked plugin", p)
	}
	u.click("plugin.pick:root")
	u.expect("依赖异常")
	u.click("plugin.remove:root")
	if u.m.form.Op != "" {
		t.Fatal("uninstall allowed before disable")
	}
	u.click("plugin.enable:root")
	completeOperation(t, u.d)
	u.frame()
	if p := installedPlugin(u.d.plugins, "root"); p.Enabled || p.DependencyBlocked {
		t.Fatal("failed to clear preference", p)
	}
	u.click("plugin.remove:root")
	u.click("plugin.confirm:uninstall:root")
	completeOperation(t, u.d)
	if installedPlugin(u.d.plugins, "root").ID != "" || !other.Enabled("extra") {
		t.Fatal("uninstall failed or affected other plugins", u.d.warning)
	}
}

func TestPluginDependencyPreflight(t *testing.T) {
	for _, failure := range []string{"missing", "checksum", "manifest", "old-core"} {
		t.Run(failure, func(t *testing.T) {
			u := newPluginSourceUI(t)
			files := dependencyFixtures(t)
			key := pluginAssets + "middle.zip"
			switch failure {
			case "missing":
				delete(files, key)
			case "checksum":
				files[key] = []byte("changed")
			case "manifest":
				from, to := files[key], files[pluginAssets+"shared.zip"]
				index := pluginAssets + "plugins.json"
				files[index] = bytes.ReplaceAll(files[index], fmt.Appendf(nil, "%x", sha256.Sum256(from)), fmt.Appendf(nil, "%x", sha256.Sum256(to)))
				files[key] = to
			case "old-core":
				u.d.connectionFor(u.d.client).snapshot.PluginDependencies = false
			}
			u.frame()
			u.click("plugin.install")
			u.m.path.SetText(pluginRootURL)
			u.click("plugin.confirm:install:")
			completeOperation(t, u.d)
			u.frame()
			if u.m.problem == "" || (failure != "old-core" && !strings.Contains(u.m.problem, "middle")) {
				t.Fatalf("%q", u.m.problem)
			}
			u.d.Refresh()
			completeOperation(t, u.d)
			if len(u.d.plugins) != 0 {
				t.Fatalf("partial install before validation: %+v", u.d.plugins)
			}
		})
	}
}

func TestPluginDependencyPartialInstall(t *testing.T) {
	u := newPluginSourceUI(t)
	files := dependencyFixtures(t)
	// Simulate a core-side conflict after the first successful upload.
	dir := filepath.Join(u.d.connectionFor(u.d.client).snapshot.Root, "Plugins", "middle")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	u.frame()
	u.click("plugin.install")
	u.m.path.SetText(pluginRootURL)
	u.click("plugin.confirm:install:")
	completeOperation(t, u.d)
	u.frame()
	if !strings.Contains(u.m.problem, "已保留依赖 shared") || len(u.d.plugins) != 1 || u.d.plugins[0].ID != "shared" || u.d.plugins[0].Enabled {
		t.Fatalf("missing partial snapshot: %+v %s", u.d.plugins, u.m.problem)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	delete(files, pluginAssets+"shared.zip")
	u.click("plugin.confirm:install:")
	completeOperation(t, u.d)
	u.frame()
	if len(u.d.plugins) != 3 || u.d.pluginModal != nil {
		t.Fatalf("retry failed: %+v %s", u.d.plugins, u.m.problem)
	}
}

func TestPluginDependencyRetry(t *testing.T) {
	u := newPluginSourceUI(t)
	files := dependencyFixtures(t)
	// A concurrent install after the desktop snapshot must not be overwritten.
	u.frame()
	u.click("plugin.install")
	u.m.path.SetText(pluginRootURL)
	shared := files[pluginAssets+"shared.zip"]
	if _, err := u.d.client.UpdateArchiveData(t.Context(), link.Request{Op: "install"}, shared); err != nil {
		t.Fatal(err)
	}
	u.click("plugin.confirm:install:")
	completeOperation(t, u.d)
	u.frame()
	if !strings.Contains(u.m.problem, "已安装") {
		t.Fatalf("expected concurrent change: %s", u.m.problem)
	}
	u.d.Refresh()
	completeOperation(t, u.d)
	u.frame()
	delete(files, pluginAssets+"shared.zip")
	u.click("plugin.confirm:install:")
	completeOperation(t, u.d)
	u.frame()
	if len(u.d.plugins) != 3 || u.d.pluginModal != nil {
		t.Fatalf("retry did not reuse installation: %+v %s", u.d.plugins, u.m.problem)
	}
}

func TestRequiredDownloads(t *testing.T) {
	root := link.Plugin{ID: "root", Dependencies: []string{"b"}}
	installed := []link.Plugin{{ID: "b", Dependencies: []string{"c"}}}
	catalog := []releases.Plugin{{ID: "b"}, {ID: "c"}}
	deps, err := requiredDownloads(root, installed, catalog)
	if err != nil || len(deps) != 1 || deps[0].ID != "c" {
		t.Fatalf("%+v %v", deps, err)
	}
	if _, err := requiredDownloads(root, installed, catalog[1:]); err == nil {
		t.Fatal("accepted unlisted dependency")
	}
	if _, err := requiredDownloads(root, append(installed, link.Plugin{ID: "root", Enabled: true}), catalog); err == nil {
		t.Fatal("unexpected automatic activation on update")
	}
	installed[0].Dependencies = []string{"root"}
	if _, err := requiredDownloads(root, installed, catalog); err == nil {
		t.Fatal("accepted cycle through installed plugin")
	}
}
