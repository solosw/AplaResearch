package link

import (
	"fmt"
	"strconv"
)

// Theme is a data-only set of overrides for the desktop palette.
type Theme map[string]string

func (t Theme) Validate() error {
	if len(t) == 0 {
		return fmt.Errorf("主题至少需要在 colors 中指定一种颜色")
	}
	for name, value := range t {
		switch name {
		case "background", "surface", "text", "muted", "accent", "selection", "border", "panel", "danger", "onAccent":
		default:
			return fmt.Errorf("未知的主题颜色 %q", name)
		}
		if len(value) == 7 && value[0] == '#' {
			if _, err := strconv.ParseUint(value[1:], 16, 24); err == nil {
				continue
			}
		}
		return fmt.Errorf("主题颜色 %s 需要 #RRGGBB 格式，例如 #24675C", name)
	}
	return nil
}
