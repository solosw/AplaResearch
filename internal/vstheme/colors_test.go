package vstheme

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

func TestParseColors(t *testing.T) {
	source := "\ufeff" + `{
		"editor.background": "#ABC", // foo /*
		"list.activeSelectionBackground": "#1Ab0",
		/* note */ "thirdParty.custom-ID_1": "#11FF33fA",
		"foreground": "#abcdef", "removed": null, /* trailing */
	}`
	got, err := ParseColors([]byte(source))
	want := map[string]string{
		"editor.background": "#aabbcc", "list.activeSelectionBackground": "#11aabb00",
		"thirdParty.custom-ID_1": "#11ff33fa", "foreground": "#abcdef",
	}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("colors %v, error %v", got, err)
	}
	if got, err := ParseColors([]byte("{}")); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty object %v, error %v", got, err)
	}
	for _, in := range []string{
		"", "null", "[]", "{,}", "{}{}", "{} /*", "{} /", "\xff{}", "{\"",
		`{"x":"#fff",,}`, `{"x":n/**/ull}`, `{"x":"#fff\"}`,
		`{"x":0}`, `{"x":"red"}`, `{"x":"#abcde"}`, `{"x":"#1fzzzz"}`,
		`{"x":"#fff;"}`, `{"x":"#fff\n"}`, `{"x":"#fff !important"}`,
		`{"":"#abc"}`, `{"x;y":null}`, `{"x y":"#def"}`, `{"a\n":"#def"}`,
		`{"colors":{"x":"#aaa"}}`, strings.Repeat("[", 65) + strings.Repeat("]", 65),
		strings.Repeat(" ", maxFileBytes) + "{}",
	} {
		if _, err := ParseColors([]byte(in)); err == nil {
			t.Errorf("accepted %.64q", in)
		}
	}
}

func TestValidateCache(t *testing.T) {
	theme := Theme{ID: "test", Label: "单独主题", Kind: "vs", Colors: map[string]string{"foreground": "#abc"}}
	p := Pack{ID: "local.test", Name: "test", Themes: []Theme{theme}}
	if err := Validate(p); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Pack){
		func(p *Pack) { p.ID = "../file" }, func(p *Pack) { p.Name = "" }, func(p *Pack) { p.Version = "x\n" },
		func(p *Pack) { p.Themes = nil }, func(p *Pack) { p.Themes = append(p.Themes, theme) },
		func(p *Pack) { p.Themes[0].Kind = "dark" }, func(p *Pack) { p.Themes[0].Label = "\u2028" },
		func(p *Pack) { p.Themes[0].ID = "a\x00b" }, func(p *Pack) { p.Themes[0].Colors = nil },
		func(p *Pack) { p.Themes[0].Colors = map[string]string{"x;": "#000"} },
		func(p *Pack) { p.Themes[0].Colors = map[string]string{"x": "#000;"} },
		func(p *Pack) { p.Themes = make([]Theme, maxThemes+1) },
		func(p *Pack) {
			colors := make(map[string]string)
			for i := 0; i <= maxColors; i++ {
				colors[fmt.Sprintf("custom.%d", i)] = "#111"
			}
			p.Themes[0].Colors = colors
		},
	} {
		bad := p
		bad.Themes = []Theme{theme}
		change(&bad)
		if err := Validate(bad); err == nil {
			t.Errorf("accepted invalid cache %+v", bad)
		}
	}
}
