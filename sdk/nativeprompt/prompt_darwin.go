package nativeprompt

import (
	"context"
	"os/exec"
)

func ask(ctx context.Context, message string) bool {
	const prompt = `on run argv
 display dialog (item 1 of argv) with title "AplaResearch · 授予权限" buttons {"取消", "允许"} default button "取消" cancel button "取消" with icon caution
end run`
	return exec.CommandContext(ctx, "/usr/bin/osascript", "-e", prompt, message).Run() == nil
}
