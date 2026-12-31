package main

import (
	"io"
	"strings"
	"testing"

	"charm.land/cvt"
	"github.com/solosw/AplaResearch/sdk/gopage"
)

func TestValidGridEvent(t *testing.T) {
	for _, e := range []gopage.Request{
		{Type: "text", Value: "输入法"}, {Type: "paste", Value: strings.Repeat("中", 2730) + "ab"},
		{Type: "key", Key: "F12", Mods: "Ctrl-⌘-Shift-Alt-Super"},
		{Type: "resize", X: 2, Y: 1}, {Type: "resize", X: 320, Y: 140},
		{Type: "scroll", Y: -140}, {Type: "scroll", Y: 140},
		{Type: "mouse", Key: "press", Value: "left"},
		{Type: "mouse", Key: "move", Value: "middle", X: 319, Y: 139, Mods: "Ctrl-Shift"},
	} {
		if !validGridEvent(e) {
			t.Errorf("rejected valid %s event", e.Type)
		}
	}
	for _, typ := range []string{"text", "paste"} {
		for _, s := range []string{"", "bad\x00data", "bad\xff", "\x1b[201~run", "\u009b201~run", "a\x1bb", "\x03", "\x7f", strings.Repeat("中", 2731)} {
			if validGridEvent(gopage.Request{Type: typ, Value: s}) {
				t.Errorf("accepted invalid %s: %.20q", typ, s)
			}
		}
	}
	for _, e := range []gopage.Request{
		{}, {Type: "keydown", Key: "⏎"}, {Type: "open"},
		{Type: "text", Value: "a", Key: "C"}, {Type: "text", Value: "a", Mods: "Alt"}, {Type: "paste", Value: "a", X: 1},
		{Type: "key", Key: "Tab", Fields: map[int]string{1: "extra"}},
		{Type: "key", Key: "Tab", Value: "a"}, {Type: "key", Key: "Tab", Y: 1},
		{Type: "key", Key: "Tab", Mods: "Ctrl-Ctrl"}, {Type: "key", Key: "Tab", Mods: "Shift-Ctrl"},
		{Type: "key", Key: "↑", Mods: "Ctrl-"}, {Type: "key", Key: "↑", Mods: "Ctrl+Alt"}, {Type: "key", Key: "↑", Mods: "Hyper"},
		{Type: "key", Key: "F13"}, {Type: "key", Key: "A"}, {Type: "key", Key: "Space", Mods: "Shift"},
		{Type: "key", Key: "AB", Mods: "Ctrl"}, {Type: "key", Key: "\x00", Mods: "Alt"}, {Type: "key", Key: "⌘", Mods: "Ctrl"},
		{Type: "resize", X: 1, Y: 1}, {Type: "resize", X: 321, Y: 1}, {Type: "resize", X: 2, Y: 0}, {Type: "resize", X: 2, Y: 141},
		{Type: "resize", X: 80, Y: 24, Mods: "Ctrl"}, {Type: "scroll", X: 1, Y: 1}, {Type: "scroll"}, {Type: "scroll", Y: 141}, {Type: "scroll", Y: -141},
		{Type: "mouse", Key: "press", Value: "left", X: -1}, {Type: "mouse", Key: "press", Value: "left", Y: -1},
		{Type: "mouse", Key: "press", Value: "left", X: 320}, {Type: "mouse", Key: "press", Value: "left", Y: 140},
		{Type: "mouse", Key: "press", Value: "left", Mods: "Other"}, {Type: "mouse", Key: "release", Value: "wheelUp"},
		{Type: "mouse", Key: "move", Value: "wheelDown"}, {Type: "mouse", Key: "click", Value: "left"}, {Type: "mouse", Key: "press", Value: "unknown"},
	} {
		if validGridEvent(e) {
			t.Errorf("accepted invalid event: %+v", e)
		}
	}
}

// CVT writes synchronously to its input pipe. Drain it concurrently, including
// tests where an event must generate no bytes.
func inputBytes(t *testing.T, modes string, events ...gopage.Request) string {
	t.Helper()
	for _, e := range events {
		if !validGridEvent(e) {
			t.Fatalf("invalid event: %+v", e)
		}
	}
	v := cvt.NewEmulator(80, 24)
	go func() {
		defer v.Close()
		v.WriteString(modes)
		for _, e := range events {
			sendInput(v, e)
		}
	}()
	buf, err := io.ReadAll(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(buf)
}

func TestSendGridKeys(t *testing.T) {
	for _, tt := range []struct{ name, mods, modes, want string }{
		{"C", "Ctrl", "", "\x03"}, {"D", "Ctrl", "", "\x04"}, {"Z", "Ctrl-Shift", "", "\x1a"},
		{"A", "Ctrl-Alt", "", "\x1b\x01"}, {"Space", "Ctrl", "", "\x00"}, {"[", "Ctrl", "", "\x1b"},
		{"B", "Alt", "", "\x1bb"}, {"B", "Shift-Alt", "", "\x1bB"},
		{"Tab", "", "", "\t"}, {"Tab", "Shift", "", "\x1b[Z"}, {"⏎", "", "", "\r"}, {"⌤", "", "", "\r"}, {"⌤", "", "\x1b=", "\x1bOM"},
		{"⎋", "", "", "\x1b"}, {"⌫", "", "", "\x7f"}, {"⌫", "Ctrl", "", "\b"}, {"⌦", "", "", "\x1b[3~"},
		{"⇱", "", "", "\x1b[H"}, {"⇲", "", "", "\x1b[F"}, {"⇞", "", "", "\x1b[5~"}, {"⇟", "", "", "\x1b[6~"},
		{"←", "", "", "\x1b[D"}, {"→", "", "", "\x1b[C"}, {"↑", "", "", "\x1b[A"}, {"↓", "", "", "\x1b[B"},
		{"←", "Ctrl", "", "\x1b[1;5D"}, {"↑", "", "\x1b[?1h", "\x1bOA"},
		{"F1", "", "", "\x1bOP"}, {"F2", "", "", "\x1bOQ"}, {"F3", "", "", "\x1bOR"}, {"F4", "", "", "\x1bOS"},
		{"F5", "", "", "\x1b[15~"}, {"F6", "", "", "\x1b[17~"}, {"F7", "", "", "\x1b[18~"}, {"F8", "", "", "\x1b[19~"},
		{"F9", "", "", "\x1b[20~"}, {"F10", "", "", "\x1b[21~"}, {"F11", "", "", "\x1b[23~"}, {"F12", "Ctrl", "", "\x1b[24;5~"},
	} {
		got := inputBytes(t, tt.modes, gopage.Request{Type: "key", Key: tt.name, Mods: tt.mods})
		if got != tt.want {
			t.Errorf("%s %s in %q: got %q want %q", tt.mods, tt.name, tt.modes, got, tt.want)
		}
	}
}

func TestSendGridPaste(t *testing.T) {
	text := gopage.Request{Type: "text", Value: "输入"}
	paste := gopage.Request{Type: "paste", Value: "甲\t乙\r\n丙"}
	if got := inputBytes(t, "", text, paste); got != text.Value+paste.Value {
		t.Errorf("plain paste: %q", got)
	}
	if got := inputBytes(t, "\x1b[?2004h", text, paste); got != text.Value+"\x1b[200~"+paste.Value+"\x1b[201~" {
		t.Errorf("bracketed paste: %q", got)
	}
}

func TestSendGridMouse(t *testing.T) {
	press := gopage.Request{Type: "mouse", Key: "press", Value: "left", X: 1, Y: 2}
	if got := inputBytes(t, "", press); got != "" {
		t.Errorf("mouse disabled: %q", got)
	}
	const modes = "\x1b[?1002h\x1b[?1006h"
	got := inputBytes(t, modes, press,
		gopage.Request{Type: "mouse", Key: "move", Value: "left", X: 2, Y: 3},
		gopage.Request{Type: "mouse", Key: "release", Value: "left", X: 3, Y: 4},
		gopage.Request{Type: "mouse", Key: "press", Value: "middle", Mods: "Ctrl"},
		gopage.Request{Type: "mouse", Key: "press", Value: "right", Mods: "Alt"},
		gopage.Request{Type: "mouse", Key: "press", Value: "wheelUp"},
		gopage.Request{Type: "mouse", Key: "press", Value: "wheelDown", X: 79, Y: 23},
		gopage.Request{Type: "mouse", Key: "press", Value: "left", X: 80})
	want := "\x1b[<0;2;3M\x1b[<32;3;4M\x1b[<0;4;5m\x1b[<17;1;1M\x1b[<10;1;1M\x1b[<64;1;1M\x1b[<65;80;24M"
	if got != want {
		t.Errorf("mouse: got %q want %q", got, want)
	}
}
