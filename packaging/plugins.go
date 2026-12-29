package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"github.com/solosw/AplaResearch/sdk"
	"github.com/solosw/AplaResearch/sdk/webasset"
	"golang.org/x/mod/semver"
)

const pluginOut = "dist/plugins"

type pluginInfo struct {
	Icon         []byte `json:"icon,omitempty"`
	iconPath     string
	build        buildOptions
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Description  string   `json:"description"`
	Dependencies []string `json:"dependencies,omitempty"`
	Asset        string   `json:"asset"`
	SHA256       string   `json:"sha256"`
}

// Validate the complete distribution before writing the first archive. Old
// ZIPs in dist/plugins must never satisfy a missing dependency.
func distributionManifests() ([]pluginInfo, error) {
	paths, err := filepath.Glob("plugins/*/plugin.json")
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no plugins/*/plugin.json found")
	}
	plugins := make([]pluginInfo, 0, len(paths))
	ids := make([]string, 0, len(paths))
	graph := make(map[string][]string, len(paths))
	// The build directories, ZIPs and catalog share a case-insensitive namespace.
	outputs := map[string]bool{"plugins.json": true}
	for _, path := range paths {
		info, err := readManifest(filepath.Base(filepath.Dir(path)))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		key := strings.ToLower(info.ID)
		if outputs[key] || outputs[key+".zip"] {
			return nil, fmt.Errorf("conflicting plugin output for %q", info.ID)
		}
		outputs[key], outputs[key+".zip"] = true, true
		plugins = append(plugins, info)
		ids = append(ids, info.ID)
		graph[info.ID] = info.Dependencies
	}
	if _, err := link.DependencyOrder(ids, graph); err != nil {
		return nil, err
	}
	return plugins, nil
}

func packagePlugins() error {
	plugins, err := distributionManifests()
	if err != nil {
		return err
	}
	iconBudget := 512 << 10 // Reserve half of the 1 MiB index for plugin metadata.
	for i, plugin := range plugins {
		info, err := buildPlugin(plugin)
		if err != nil {
			return fmt.Errorf("%s: %w", plugin.ID, err)
		}
		if base64.StdEncoding.EncodedLen(len(info.Icon)) > iconBudget {
			info.Icon = nil
		}
		iconBudget -= base64.StdEncoding.EncodedLen(len(info.Icon))
		plugins[i] = info
	}
	data, err := json.MarshalIndent(struct {
		Plugins []pluginInfo `json:"plugins"`
	}{plugins}, "", "  ")
	if err != nil {
		return err
	}
	if len(data)+1 > 1<<20 {
		return fmt.Errorf("plugins.json exceeds 1 MiB")
	}
	return os.WriteFile(filepath.Join(pluginOut, "plugins.json"), append(data, '\n'), 0644)
}

func readManifest(name string) (pluginInfo, error) {
	if !sdk.ValidPluginID(name) || strings.EqualFold(name, "plugins.json") {
		return pluginInfo{}, fmt.Errorf("invalid plugin id %q", name)
	}
	var m struct {
		pluginInfo
		Icon            json.RawMessage `json:"icon"`
		Dependencies    json.RawMessage `json:"dependencies"`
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
	if m.ID != name || strings.TrimSpace(m.Name) == "" || !semver.IsValid("v"+strings.TrimPrefix(m.Version, "v")) {
		return pluginInfo{}, fmt.Errorf("invalid plugin id, name or version for %q", name)
	}
	m.pluginInfo.Dependencies, err = link.ParseDependencies(m.ID, m.Dependencies)
	if err != nil {
		return pluginInfo{}, err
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
	// Build options belong to the source tree, never the installation manifest.
	config := filepath.Join("plugins", name, "build.json")
	data, err = os.ReadFile(config)
	if err != nil && !os.IsNotExist(err) {
		return pluginInfo{}, err
	}
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m.build); err != nil {
			return pluginInfo{}, fmt.Errorf("%s: %w", config, err)
		}
		if !json.Valid(data) || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
			return pluginInfo{}, fmt.Errorf("%s: expected one JSON object", config)
		}
		for _, system := range m.build.CGO {
			if !slices.Contains(systems, system) {
				return pluginInfo{}, fmt.Errorf("%s: unsupported cgo target %q", config, system)
			}
		}
	}
	return m.pluginInfo, nil
}

func packagePlugin(name string) (pluginInfo, error) {
	info, err := readManifest(name)
	if err != nil {
		return pluginInfo{}, err
	}
	if len(info.Dependencies) > 0 {
		if _, err := distributionManifests(); err != nil {
			return pluginInfo{}, err
		}
	}
	return buildPlugin(info)
}

func buildPlugin(info pluginInfo) (pluginInfo, error) {
	name := info.ID
	info.Asset = name + ".zip"
	src := "./plugins/" + name
	// Without its own module, go build would silently use the host's go.mod.
	if mod, err := os.Lstat(filepath.Join(src, "go.mod")); err != nil || !mod.Mode().IsRegular() {
		return pluginInfo{}, fmt.Errorf("%s requires its own go.mod", src)
	}
	err := packageDir(filepath.Join(pluginOut, name), func(dir string) error {
		if err := copyPluginAssets(src, dir, info); err != nil {
			return err
		}
		for path, want := range info.build.AssetsSHA256 {
			data, err := fs.ReadFile(os.DirFS(dir), path)
			if err != nil {
				return err
			}
			if fmt.Sprintf("%x", sha256.Sum256(data)) != want {
				return fmt.Errorf("SHA-256 mismatch for %s/%s", name, path)
			}
		}
		for _, goos := range systems {
			for _, arch := range architectures {
				t := target{goos, arch}
				if err := t.build(src, filepath.Join(dir, t.pluginEntry(name)), info.build); err != nil {
					return err
				}
			}
		}
		// AddFS records timestamps for directories as well as files. Normalize
		// just the staged plugin so rebuilding one ZIP preserves its index hash.
		stamp := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, stamp, stamp)
		}); err != nil {
			return err
		}
		var err error
		archive := filepath.Join(pluginOut, info.Asset)
		info.SHA256, err = zipDir(dir, archive)
		if err != nil {
			return err
		}
		stat, err := os.Stat(archive)
		if err != nil {
			return err
		}
		if stat.Size() > link.MaxArchiveSize {
			return fmt.Errorf("%s exceeds the download limit of %d MiB", info.Asset, link.MaxArchiveSize>>20)
		}
		return nil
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
			if strings.HasPrefix(entry.Name(), ".") || (!strings.Contains(path, "/") && path != "assets" && path != "static" && path != "dist") {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			return nil
		}
		if strings.HasPrefix(path, "dist/") && !webasset.Valid(path) {
			return nil
		}
		if !strings.Contains(path, "/") && path != "plugin.json" && path != "README.md" && path != "LICENSE" {
			if strings.EqualFold(path, "vite.config.js") {
				return nil
			}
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
