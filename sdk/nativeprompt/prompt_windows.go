package nativeprompt

import (
	"context"

	"golang.org/x/sys/windows"
)

func ask(ctx context.Context, message string) bool {
	text, _ := windows.UTF16PtrFromString(message)
	title, _ := windows.UTF16PtrFromString("AplaResearch · 授予权限")
	choice, err := windows.MessageBox(0, text, title, windows.MB_OKCANCEL|windows.MB_DEFBUTTON2|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND)
	return err == nil && choice == 1 && ctx.Err() == nil
}
