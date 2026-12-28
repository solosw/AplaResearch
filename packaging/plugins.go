package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"aplaresearch/internal/store"
	"golang.org/x/mod/semver"
)

const pluginOut = "dist/plugins"

var pluginID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]*$")

type pluginInfo struct {
	Icon        []byte `json:"icon,omitempty"`
	iconPath    string
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Asset       string `json:"asset"`
	SHA256      string `json:"sha256"`
}

func packagePlugins() error {
	paths, err := filepath.Glob("plugins/*/plugin.json")
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return fmt.Errorf("no plugins/*/plugin.json found")
	}
	var index struct {
		Plugins []pluginInfo `json:"plugins"`
	}
	iconBudget := 512 << 10 // Reserve half of the 1 MiB index for plugin metadata.
	for _, path := range paths {
		info, err := packagePlugin(filepath.Base(filepath.Dir(path)))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if base64.StdEncoding.EncodedLen(len(info.Icon)) > iconBudget {
			info.Icon = nil
		}
		iconBudget -= base64.StdEncoding.EncodedLen(len(info.Icon))
		index.Plugins = append(index.Plugins, info)
	}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	if len(data)+1 > 1<<20 {
		return fmt.Errorf("plugins.json exceeds 1 MiB")
	}
	return os.WriteFile(filepath.Join(pluginOut, "plugins.json"), append(data, '\n'), 0644)
}

func readManifest(name string) (pluginInfo, error) {
	var m struct {
		pluginInfo
		Icon            json.RawMessage `json:"icon"`
		Entry, Platform json.RawMessage
		Entries         map[string]string
	}
	data, err := os.ReadFile(filepath.Join("plugins", name, "plugin.json"))
	if err != nil {
		return pluginInfo{}, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return pluginInfo{}, err
	}
	if m.ID != name || !pluginID.MatchString(name) || strings.TrimSpace(m.Name) == "" || !semver.IsValid("v"+strings.TrimPrefix(m.Version, "v")) {
		return pluginInfo{}, fmt.Errorf("invalid plugin id, name or version for %q", name)
	}
	if m.Entry != nil || m.Platform != nil || len(m.Entries) != len(systems)*len(architectures) {
		return pluginInfo{}, fmt.Errorf("expected a multi-platform entries map")
	}
	for _, goos := range systems {
		for _, arch := range architectures {
			t := target{goos, arch}
			key := goos + "-" + arch
			if want := t.pluginEntry(name); m.Entries[key] != want {
				return pluginInfo{}, fmt.Errorf("entries[%s] must be %q", key, want)
			}
		}
	}
	m.iconPath, m.pluginInfo.Icon, err = store.ReadPluginIcon(filepath.Join("plugins", name), m.Icon)
	if err != nil {
		return pluginInfo{}, fmt.Errorf("icon: %w", err)
	}
	return m.pluginInfo, nil
}

func packagePlugin(name string) (pluginInfo, error) {
	info, err := readManifest(name)
	if err != nil {
		return pluginInfo{}, err
	}
	info.Asset = name + ".zip"
	src := "./plugins/" + name
	err = packageDir(filepath.Join(pluginOut, name), func(dir string) error {
		for _, goos := range systems {
			for _, arch := range architectures {
				t := target{goos, arch}
				if err := t.build(src, filepath.Join(dir, t.pluginEntry(name))); err != nil {
					return err
				}
			}
		}
		if err := copyPluginAssets(src, dir, info); err != nil {
			return err
		}
		if name == "terminal" {
			if err := packageXterm(dir); err != nil {
				return err
			}
		}
		var err error
		info.SHA256, err = zipDir(dir, filepath.Join(pluginOut, info.Asset))
		return err
	})
	return info, err
}

// Keep runtime assets, never local bin/, agent configuration, history or source files.
func copyPluginAssets(src, dir string, info pluginInfo) error {
	if info.iconPath != "" {
		path := filepath.Join(dir, filepath.FromSlash(info.iconPath))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(path, info.Icon, 0644); err != nil {
			return err
		}
	}
	return fs.WalkDir(os.DirFS(src), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == "." || path == info.iconPath {
			return nil
		}
		if entry.IsDir() {
			if strings.HasPrefix(entry.Name(), ".") || (!strings.Contains(path, "/") && path != "assets" && path != "static") {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			return nil
		}
		if !strings.Contains(path, "/") && path != "plugin.json" && path != "README.md" && path != "LICENSE" {
			switch filepath.Ext(path) {
			case ".js", ".css", ".html", ".svg", ".png", ".jpg", ".webp", ".wasm":
			default:
				return nil
			}
		}
		dest := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		return copyFile(filepath.Join(src, path), dest)
	})
}
