package pages

import (
	"context"
	"os/exec"
	"strings"
)

func init() {
	nativeZIP = func(ctx context.Context) (string, error) {
		const script = `try
    return POSIX path of (choose file with prompt "选择插件 ZIP 文件" of type {"zip"})
on error number -128
    return ""
end try`
		out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).Output()
		return strings.TrimSuffix(string(out), "\n"), err
	}
}
