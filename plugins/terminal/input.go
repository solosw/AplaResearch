package main

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/solosw/AplaResearch/sdk/gopage"
)

// Gio sends key.Name and Modifiers.String() on the wire. Keep the plugin
// independent of the desktop renderer and its platform dependencies.
var gridKeys = map[string]rune{
	"←": cvt.KeyLeft, "→": cvt.KeyRight, "↑": cvt.KeyUp, "↓": cvt.KeyDown,
	"⏎": cvt.KeyEnter, "⌤": cvt.KeyKpEnter, "⎋": cvt.KeyEscape, "Tab": cvt.KeyTab,
	"⇱": cvt.KeyHome, "⇲": cvt.KeyEnd, "⇞": cvt.KeyPgUp, "⇟": cvt.KeyPgDown,
	"⌫": cvt.KeyBackspace, "⌦": cvt.KeyDelete,
	"F1": cvt.KeyF1, "F2": cvt.KeyF2, "F3": cvt.KeyF3, "F4": cvt.KeyF4,
	"F5": cvt.KeyF5, "F6": cvt.KeyF6, "F7": cvt.KeyF7, "F8": cvt.KeyF8,
	"F9": cvt.KeyF9, "F10": cvt.KeyF10, "F11": cvt.KeyF11, "F12": cvt.KeyF12,
}

func gridModifiers(s string) (cvt.KeyMod, bool) {
	var mods cvt.KeyMod
	if s == "" {
		return 0, true
	}
	// Only accept Gio's order, without duplicates or empty components.
	for _, m := range [...]struct {
		name string
		bit  cvt.KeyMod
	}{
		{"Ctrl", cvt.ModCtrl}, {"⌘", uv.ModSuper}, {"Shift", cvt.ModShift},
		{"Alt", cvt.ModAlt}, {"Super", uv.ModSuper},
	} {
		name, rest, more := strings.Cut(s, "-")
		if name != m.name {
			continue
		}
		mods |= m.bit
		if !more {
			return mods, true
		}
		s = rest
	}
	return 0, false
}

func gridKeyPress(e gopage.Request) (cvt.KeyPressEvent, bool) {
	mods, ok := gridModifiers(e.Mods)
	if !ok {
		return cvt.KeyPressEvent{}, false
	}
	if code, ok := gridKeys[e.Key]; ok {
		return cvt.KeyPressEvent{Code: code, Mod: mods}, true
	}
	// Ordinary typing (including IME commits) arrives separately as text.
	if mods&(cvt.ModCtrl|cvt.ModAlt) == 0 || e.Key == "⌘" {
		return cvt.KeyPressEvent{}, false
	}
	if e.Key == "Space" {
		return cvt.KeyPressEvent{Code: cvt.KeySpace, Mod: mods}, true
	}
	r, n := utf8.DecodeRuneInString(e.Key)
	if n != len(e.Key) || r == utf8.RuneError || !unicode.IsGraphic(r) || unicode.IsSpace(r) {
		return cvt.KeyPressEvent{}, false
	}
	// Gio uppercases letter names even without Shift. CVT expects the
	// unshifted code and, for Alt+Shift, the actual printable text.
	key := cvt.KeyPressEvent{Code: unicode.ToLower(r), Mod: mods}
	if mods&cvt.ModShift != 0 && mods&cvt.ModCtrl == 0 {
		key.Text = e.Key
	}
	return key, true
}

var gridButtons = map[string]cvt.MouseButton{
	"left": cvt.MouseLeft, "middle": cvt.MouseMiddle, "right": cvt.MouseRight,
	"wheelUp": cvt.MouseWheelUp, "wheelDown": cvt.MouseWheelDown,
}

func validGridEvent(e gopage.Request) bool {
	if len(e.Fields) != 0 || len(e.Value) > 8<<10 || len(e.Mods) > len("Ctrl-⌘-Shift-Alt-Super") {
		return false
	}
	switch e.Type {
	case "text", "paste":
		if e.Key != "" || e.Mods != "" || e.X != 0 || e.Y != 0 || e.Value == "" || !utf8.ValidString(e.Value) {
			return false
		}
		// Never let clipboard text close a bracketed paste (ESC or C1 CSI)
		// or synthesize control keys. Preserve multiline and tabular input.
		for _, r := range e.Value {
			if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
				return false
			}
		}
		return true
	case "key":
		_, ok := gridKeyPress(e)
		return ok && e.Value == "" && e.X == 0 && e.Y == 0
	case "resize", "scroll":
		if e.Key != "" || e.Mods != "" || e.Value != "" {
			return false
		}
		if e.Type == "scroll" {
			return e.X == 0 && e.Y != 0 && e.Y >= -140 && e.Y <= 140
		}
		return e.X >= 2 && e.X <= 320 && e.Y >= 1 && e.Y <= 140
	case "mouse":
		if _, ok := gridModifiers(e.Mods); !ok || e.X < 0 || e.X >= 320 || e.Y < 0 || e.Y >= 140 {
			return false
		}
		button, ok := gridButtons[e.Value]
		return ok && (e.Key == "press" || (e.Key == "release" || e.Key == "move") && button <= cvt.MouseRight)
	}
	return false
}

// sendInput receives validated events. CVT chooses the wire sequences from
// the application's current cursor, keypad, keyboard, paste and mouse modes.
func sendInput(v *cvt.Emulator, e gopage.Request) {
	switch e.Type {
	case "text":
		v.SendText(e.Value)
	case "paste":
		v.Paste(e.Value)
	case "key":
		key, _ := gridKeyPress(e)
		v.SendKey(key)
	case "mouse":
		// A resize may have arrived after this pointer event was queued.
		if e.X >= v.Width() || e.Y >= v.Height() {
			return
		}
		mods, _ := gridModifiers(e.Mods)
		m := cvt.MouseClick{X: e.X, Y: e.Y, Button: gridButtons[e.Value], Mod: mods}
		switch e.Key {
		case "move":
			v.SendMouse(cvt.MouseMotion(m))
		case "release":
			v.SendMouse(cvt.MouseRelease(m))
		case "press":
			if m.Button == cvt.MouseWheelUp || m.Button == cvt.MouseWheelDown {
				v.SendMouse(cvt.MouseWheel(m))
			} else {
				v.SendMouse(m)
			}
		}
	}
}
