// Package vstheme imports data from VS Code color themes without loading extension code.
package vstheme

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Pack struct {
	ID, Name, Version string
	Themes            []Theme
}

type Theme struct {
	ID, Label, Kind string
	Colors          map[string]string
}

const (
	maxThemes     = 64
	maxColors     = 4096
	maxPackColors = 65536
	maxFileBytes  = 2 << 20
)

var (
	identifier = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$")
	hexColor   = regexp.MustCompile("^#([0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$")
)

func validText(s string) bool {
	return len(s) <= 512 && utf8.ValidString(s) && strings.TrimSpace(s) != "" &&
		strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.ContainsAny(s, "\u2028\u2029")
}

// Validate checks the complete cached pack, including user-visible metadata.
func Validate(p Pack) error {
	if !identifier.MatchString(p.ID) || !validText(p.Name) || p.Version != "" && !validText(p.Version) {
		return errors.New("主题包的标识、名称或版本无效")
	}
	if len(p.Themes) == 0 || len(p.Themes) > maxThemes {
		return fmt.Errorf("每个主题包应提供 1 至 %d 套配色", maxThemes)
	}
	seen := make(map[string]bool)
	total := 0
	for _, t := range p.Themes {
		if !identifier.MatchString(t.ID) || seen[t.ID] || !validText(t.Label) {
			return errors.New("主题标识或标题无效，或包内标识重复")
		}
		seen[t.ID] = true
		switch t.Kind {
		case "vs", "vs-dark", "hc-black", "hc-light":
		default:
			return errors.New("不支持的主题类型")
		}
		total += len(t.Colors)
		if len(t.Colors) == 0 || len(t.Colors) > maxColors || total > maxPackColors {
			return errors.New("主题缺少工作台配色或颜色项过多")
		}
		for key, value := range t.Colors {
			if !identifier.MatchString(key) || !hexColor.MatchString(value) {
				return errors.New("主题颜色名称或色值无效")
			}
		}
	}
	return nil
}

// ParseColors accepts a direct JSONC color object. Null clears an override.
func ParseColors(data []byte) (map[string]string, error) {
	var values map[string]*string
	if err := decode(data, &values); err != nil {
		return nil, err
	}
	if values == nil {
		return nil, errors.New("请填写颜色对象，例如 {}")
	}
	colors := make(map[string]string)
	if err := merge(colors, values); err != nil {
		return nil, err
	}
	return colors, nil
}

func merge(colors map[string]string, values map[string]*string) error {
	if len(values) > maxColors {
		return errors.New("颜色项过多")
	}
	for key, value := range values {
		if !identifier.MatchString(key) {
			return errors.New("颜色名称只能使用英文字母、数字、点、下划线或短横线，且须以字母或数字开头")
		}
		if value == nil {
			delete(colors, key)
			continue
		}
		if !hexColor.MatchString(*value) {
			return fmt.Errorf("%s 需要 #RGB、#RGBA、#RRGGBB 或 #RRGGBBAA 格式的颜色", key)
		}
		v := strings.ToLower(*value)
		if len(v) <= 5 {
			expanded := []byte{'#'}
			for i := 1; i < len(v); i++ {
				expanded = append(expanded, v[i], v[i])
			}
			v = string(expanded)
		}
		colors[key] = v
	}
	if len(colors) > maxColors {
		return errors.New("继承后的颜色项过多")
	}
	return nil
}

// Replace only comments and trailing commas outside strings. Keep whitespace
// between adjacent tokens so comments cannot turn invalid JSON into a value.
func decode(data []byte, dst any) error {
	if len(data) > maxFileBytes || !utf8.Valid(data) {
		return errors.New("主题文件必须是 2 MiB 以内的 UTF-8 文本")
	}
	b := bytes.Clone(bytes.TrimPrefix(data, []byte("\ufeff")))
	depth, last, comma := 0, -1, -1
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case ' ', '\t', '\n', '\r':
			continue
		case '"':
			for i++; i < len(b) && b[i] != '"'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
		case '/':
			if i+1 >= len(b) {
				return errors.New("无效的 JSONC 注释")
			}
			start := i
			switch b[i+1] {
			case '/':
				i += 2
				for i < len(b) && b[i] != '\n' && b[i] != '\r' {
					i++
				}
			case '*':
				n := bytes.Index(b[i+2:], []byte("*/"))
				if n < 0 {
					return errors.New("JSONC 块注释未结束")
				}
				i += n + 4
			default:
				return errors.New("无效的 JSONC 注释")
			}
			for j := start; j < i; j++ {
				b[j] = ' '
			}
			i--
			continue
		case '{', '[':
			depth++
			if depth > 64 {
				return errors.New("JSON 嵌套超过 64 层")
			}
		case ',':
			if last >= 0 && b[last] != '{' && b[last] != '[' && b[last] != ',' {
				comma = i
			}
		case '}', ']':
			depth--
			if last >= 0 && last == comma {
				b[comma] = ' '
			}
		}
		last = i
	}
	return json.Unmarshal(b, dst)
}
