package nativevue

import (
	"image/color"
	"strings"
	"testing"

	"gioui.org/font"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func TestCSSLengthValues(t *testing.T) {
	for input, want := range map[string]unit.Dp{
		"calc(12rem / 14)": 15, "min(440px, calc(100vh - 100% - 26px))": 274,
		"min(410px, calc(100vw - 20px))": 380, "clamp(160px, 29%, 230px)": 160,
		"clamp(6px, 1.8vw, 20px)": 7.2, "max(25px, 1.6em)": 28,
		"calc(50% - 2 * (3px + 4px))": 136, "calc(100% / 2 / 3)": 50,
		"calc(1px / 0)": -1, "calc(3px + 1)": -1, "calc(1px * 2px)": -1,
		"calc(3px - 4px)": -1, "min(1px,2fr)": -1, "calc(1px)junk": -1,
		"clamp(0px,10%)": -1, "NaN": -1, "max(2px,)": -1, "auto": -1,
		strings.Repeat("calc(", 40) + "1px" + strings.Repeat(")", 40): -1,
		"calc(" + strings.Repeat("1px + ", 200) + "1px)":              -1,
	} {
		if got := cssLength(input, 300, 400, 600, 17.5, -1); got != want {
			t.Errorf("%s: got %v, want %v", input, got, want)
		}
	}
	if cssDP("50%", 17) != 17 {
		t.Fatal("missing containing block")
	}
}

func TestCSSColorValues(t *testing.T) {
	current := color.NRGBA{40, 110, 240, 255}
	fallback := color.NRGBA{1, 2, 3, 4}
	for input, want := range map[string]color.NRGBA{
		"currentColor": current,
		"color-mix(in srgb, currentColor 14%, transparent)":                 {40, 110, 240, 36},
		"color-mix(in srgb, #f00, rgb(0, 0, 255) 25%)":                      {191, 0, 64, 255},
		"color-mix(in srgb, #fff 20%, #000 20%)":                            {128, 128, 128, 102},
		"color-mix(in srgb, #f00 75%, #00f 75%)":                            {128, 0, 128, 255},
		"color-mix(in srgb,color-mix(in srgb,white,black) 50%,transparent)": {128, 128, 128, 128},
		"rgb(100% 0% 50% / 20%)":                                            {255, 0, 128, 51}, "#1234": {17, 34, 51, 68},
		"color-mix(in srgb, invalid, transparent)":                                         fallback,
		"color-mix(in srgb, white 0%,black 0%)":                                            fallback,
		"color-mix(in srgb, currentColor NaN%, transparent)":                               fallback,
		strings.Repeat("color-mix(in srgb,white,", 12) + "black" + strings.Repeat(")", 12): fallback,
	} {
		if got := cssColor(input, current, fallback); got != want {
			t.Errorf("%s: got %v, want %v", input, got, want)
		}
	}
}

func TestFontFallback(t *testing.T) {
	s := scene{View: &View{Fallback: "Chinese"}, theme: material.NewTheme()}
	s.theme.Face = "Preferred, Chinese"
	for family, want := range map[string]font.Typeface{
		"monospace":                  "monospace, Chinese",
		"Menlo, Consolas, monospace": "Menlo, Consolas, monospace, Chinese",
		"system-ui, sans-serif":      s.theme.Face,
	} {
		label := material.Label(s.theme, 14, "终端就绪")
		s.styleLabel(&Node{Tag: "div", Style: map[string]string{"font-family": family}}, &label)
		if label.Font.Typeface != want {
			t.Errorf("%s: got %q, want %q", family, label.Font.Typeface, want)
		}
	}
}

func TestCSSLabelValues(t *testing.T) {
	s := scene{theme: material.NewTheme(), rem: 21}
	n := &Node{Tag: "span", Style: map[string]string{"font-size": "calc(12rem / 14)", "font-weight": "max(550,400)", "font-style": "italic", "line-height": "1.5", "font-family": "monospace"}}
	label := material.Label(s.theme, s.fontSize(n), "示例")
	s.styleLabel(n, &label)
	if label.TextSize != 18 || label.LineHeight != 27 || label.LineHeightScale != 1 || label.Font.Weight != font.SemiBold || label.Font.Style != font.Italic || label.Font.Typeface != "monospace" {
		t.Fatalf("unexpected label %+v", label)
	}
	n.Style["line-height"] = "20px"
	n.Style["font-weight"] = "max(500,700)"
	s.styleLabel(n, &label)
	if label.LineHeight != 20 || label.Font.Weight != font.Bold {
		t.Fatal(label.LineHeight, label.Font.Weight)
	}
}
