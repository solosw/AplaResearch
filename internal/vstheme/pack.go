package vstheme

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

type contribution struct {
	ID, Label, UITheme, Path string
}

type manifest struct {
	Name, DisplayName, Publisher, Version string
	Contributes                           struct{ Themes []contribution }
}

func stableID(value string) string {
	return fmt.Sprintf("theme-%x", sha256.Sum256([]byte(value)))
}

func fileLabel(name string) string {
	return strings.TrimSuffix(path.Base(name), path.Ext(name))
}

func (l *loader) load(ctx context.Context, standalone string) (Pack, error) {
	if standalone != "" {
		file := filepath.Base(standalone)
		t, err := l.theme(ctx, contribution{ID: "default", Path: file})
		if err != nil {
			return Pack{}, err
		}
		return Pack{ID: stableID(standalone), Name: t.Label, Themes: []Theme{t}}, nil
	}
	var m manifest
	if err := l.readJSON(ctx, "package.json", &m); err != nil {
		return Pack{}, fmt.Errorf("无法读取主题包根目录的 package.json: %w", err)
	}
	if !identifier.MatchString(m.Name) || m.Publisher != "" && !identifier.MatchString(m.Publisher) {
		return Pack{}, errors.New("package.json 的 name 或 publisher 无效")
	}
	if len(m.Contributes.Themes) == 0 || len(m.Contributes.Themes) > maxThemes {
		return Pack{}, fmt.Errorf("package.json 的 contributes.themes 需要 1 至 %d 个主题", maxThemes)
	}
	messages, err := l.messages(ctx)
	if err != nil {
		return Pack{}, err
	}
	p := Pack{ID: m.Name, Name: messages.label(m.DisplayName, m.Name), Version: m.Version}
	if m.Publisher != "" {
		p.ID = m.Publisher + "." + m.Name
	}
	p.ID = strings.ToLower(p.ID)
	for _, c := range m.Contributes.Themes {
		c.Label = messages.label(c.Label, "")
		t, err := l.theme(ctx, c)
		if err != nil {
			return Pack{}, err
		}
		p.Themes = append(p.Themes, t)
	}
	return p, nil
}

type messages map[string]string

func (l *loader) messages(ctx context.Context) (messages, error) {
	out := make(messages)
	for _, name := range []string{"package.nls.json", "package.nls.zh-cn.json"} {
		var table map[string]json.RawMessage
		if err := l.readJSON(ctx, name, &table); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for k, v := range table {
			var text string
			if json.Unmarshal(v, &text) != nil {
				var entry struct{ Message string }
				if json.Unmarshal(v, &entry) != nil {
					continue
				}
				text = entry.Message
			}
			if text != "" {
				out[k] = text
			}
		}
	}
	return out, nil
}

func (m messages) label(label, fallback string) string {
	if len(label) > 2 && label[0] == '%' && label[len(label)-1] == '%' {
		label = m[label[1:len(label)-1]]
	}
	if label == "" {
		return fallback
	}
	return label
}

func (l *loader) theme(ctx context.Context, c contribution) (Theme, error) {
	colors := make(map[string]string)
	name := path.Clean(c.Path)
	label, kind, err := l.inherit(ctx, name, colors, make(map[string]bool))
	if err != nil {
		return Theme{}, err
	}
	if c.Label != "" {
		label = c.Label
	} else if label == "" {
		label = fileLabel(name)
	}
	if c.UITheme != "" {
		kind = c.UITheme
	}
	if kind == "" {
		kind = inferKind(colors["editor.background"])
	}
	// Neither translations nor reordering contributions should change a saved selection.
	id := c.ID
	if id == "" {
		id = stableID(name + "\x00" + c.UITheme)
	} else if !identifier.MatchString(id) {
		id = stableID(id)
	}
	return Theme{ID: id, Label: label, Kind: kind, Colors: colors}, nil
}

func inferKind(background string) string {
	if len(background) >= 7 {
		v, _ := strconv.ParseUint(background[1:7], 16, 24)
		if 299*(v>>16)+587*((v>>8)&255)+114*(v&255) >= 128000 {
			return "vs"
		}
	}
	return "vs-dark"
}

// VS Code themes can inherit one other file, relative to the file that
// declares the include. Apply the parent first, then overrides and removals.
func (l *loader) inherit(ctx context.Context, name string, colors map[string]string, seen map[string]bool) (string, string, error) {
	if seen[name] || len(seen) >= 16 {
		return "", "", errors.New("主题 include 出现循环或超过 16 层")
	}
	seen[name] = true
	var doc struct {
		Name, Type, Include string
		Colors              map[string]*string
	}
	if err := l.readJSON(ctx, name, &doc); err != nil {
		return "", "", err
	}
	kind := ""
	if doc.Include != "" {
		if path.IsAbs(doc.Include) {
			return "", "", errors.New("主题 include 不能是绝对路径")
		}
		var err error
		_, kind, err = l.inherit(ctx, path.Join(path.Dir(name), doc.Include), colors, seen)
		if err != nil {
			return "", "", err
		}
	}
	switch doc.Type {
	case "light", "vs":
		kind = "vs"
	case "dark", "vs-dark":
		kind = "vs-dark"
	case "hc", "hc-black":
		kind = "hc-black"
	case "hcLight", "hc-light":
		kind = "hc-light"
	}
	if err := merge(colors, doc.Colors); err != nil {
		return "", "", fmt.Errorf("%s: %w", name, err)
	}
	return doc.Name, kind, nil
}
