package nativevue

import (
	"strings"
	"testing"
)

func TestStylesCascade(t *testing.T) {
	label := &Node{Tag: "#text", Text: "One"}
	button := &Node{Tag: "button", Attr: map[string]string{"id": "save", "class": "item primary", "aria-pressed": "true", "disabled": "", "style": "padding: 5px; border: none; display: none"}, Children: []*Node{label}}
	panel := &Node{Tag: "section", Attr: map[string]string{"class": "panel"}, Children: []*Node{button}}
	root := &Node{Tag: "body", Attr: map[string]string{"class": "vscode-dark"}, Children: []*Node{panel}}
	ApplyStyles(root, `
 /* comments containing braces { */
 :root { --base:var(--vscode-focusBorder, #aaa); --gold:var(--base); color:#ddd; font-size:14px }
 .vscode-dark .panel { --base:#bbb; display:grid }
 .panel > button.item.primary[aria-pressed=true] {background:var(--gold); border:1px solid var(--base) !important;display:flex}
 body>button {margin:1px}
 #save {padding:12px;color:inherit;gap:1px}
 button {color:red;gap:2px;line-height:1.2}
 .item {line-height:1.5} .primary {line-height:1.6}
 button:hover, button::before {background:red}
 button:disabled {opacity:.5}
 `, map[string]string{"--vscode-focusBorder": "#abcd12"}, 500)
	for key, want := range map[string]string{"color": "#ddd", "padding": "5px", "border": "1px solid #bbb", "display": "none", "gap": "1px", "line-height": "1.6", "background": "#abcd12", "opacity": ".5", "margin": ""} {
		if got := button.Style[key]; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if label.Style["font-size"] != "14px" || label.Style["color"] != "#ddd" || label.Style["display"] != "" {
		t.Fatal(label.Style)
	}
}

func TestStylesViewport(t *testing.T) {
	css := `@keyframes spin { to {transform:rotate(1turn)} }
 .ports {display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr) auto}
 @media(max-width: 365px) {.ports {grid-template-columns:minmax(0,1fr)}}
 @media (min-width: 366px) {.ports {gap:7px}}
 @media (max-height: 230px) {.ports {display:none}}
 [data-name="a,b"] {--icon:url("data:image/svg+xml;a{b}");color:var(--missing, var(--vscode-app, rgb(1,2,3)))}
 `
	n := &Node{Tag: "div", Attr: map[string]string{"class": "ports", "data-name": "a,b"}}
	ApplyStyles(n, css, nil, 365)
	if n.Style["grid-template-columns"] != "minmax(0,1fr)" || n.Style["color"] != "rgb(1,2,3)" || n.Style["display"] != "grid" || n.Style["gap"] != "" || n.Style["--icon"] != `url("data:image/svg+xml;a{b}")` {
		t.Fatal(n.Style)
	}
	ApplyStyles(n, css, map[string]string{"--vscode-app": "#fff"}, 366)
	if n.Style["gap"] != "7px" || n.Style["color"] != "#fff" || n.Style["grid-template-columns"] != "minmax(0,1fr) minmax(0,1fr) auto" {
		t.Fatal(n.Style)
	}
}

func TestStylesPluginSelectors(t *testing.T) {
	keyword := &Node{Tag: "span", Attr: map[string]string{"class": "hljs-keyword"}}
	code := &Node{Tag: "pre", Attr: map[string]string{"class": "md-code"}, Children: []*Node{keyword}}
	first := &Node{Tag: "button", Attr: map[string]string{"data-file": "go.MOD", "aria-pressed": "true"}}
	last := &Node{Tag: "button", Attr: map[string]string{"data-file": "main.GO", "class": "muted"}}
	root := &Node{Tag: "body", Attr: map[string]string{"class": "vscode-dark"}, Children: []*Node{{Tag: "#text", Text: " "}, code, first, last, {Tag: "#comment"}}}
	ApplyStyles(root, `body:is(.vscode-dark,.vscode-high-contrast){--syntax-keyword:#ccc}
	.md-code:first-child :is(.hljs-keyword,.hljs-meta){color:var(--syntax-keyword)}
	body > :where(.md-code, #id){margin:4px}
	body > pre{margin:3px}
	button:not(.muted,:disabled)[aria-pressed=true]{display:flex}
	button:first-of-type[data-file="go.mod" i]{padding:2px}
	button:last-of-type[data-file$=".go" i]{padding:4px}
	button:last-child[data-file^=main][data-file*="."]{margin:5px}
	[class~=muted]{gap:6px}
	button:not(:unknown),button:is(.muted, :bad),button::before{color:red}`, nil, 600)
	if keyword.Style["color"] != "#ccc" || code.Style["margin"] != "3px" {
		t.Fatal(keyword.Style, code.Style)
	}
	if first.Style["padding"] != "2px" || first.Style["display"] != "flex" || first.Style["margin"] != "" {
		t.Fatal(first.Style)
	}
	if last.Style["padding"] != "4px" || last.Style["display"] != "" || last.Style["margin"] != "5px" || last.Style["gap"] != "6px" || last.Style["color"] != "" {
		t.Fatal(last.Style)
	}
}

func TestStylesStates(t *testing.T) {
	button := &Node{Tag: "button", Attr: map[string]string{"style": "padding: 8px; border:0"}}
	root := &Node{Tag: "body", Children: []*Node{button}}
	const css = `body {--hover:#bbb; color:#ddd}
	button {--fill:#000;background:var(--fill);margin:2px}
	button:hover:not(:disabled) {--fill:var(--hover);padding:5px;border:1px solid red!important}
	body > button:focus-visible {color:blue}
	body:hover button, button:focus-within {margin:0}`
	ApplyStyles(root, css, nil, 300)
	if button.Style["background"] != "#000" || button.Hover["background"] != "#bbb" || button.Hover["color"] != "#ddd" || button.Hover["padding"] != "8px" || button.Hover["border"] != "1px solid red" || button.Focus["color"] != "blue" || button.Focus["margin"] != "2px" || button.Focus["background"] != "#000" {
		t.Fatal(button.Style, button.Hover, button.Focus)
	}
	button.Attr["disabled"] = ""
	ApplyStyles(root, css, nil, 300)
	if button.Hover != nil {
		t.Fatal(button.Hover)
	}
	ApplyStyles(root, `button:not(:hover){background:red} button:focus{color:blue}`, nil, 300)
	if button.Style["background"] != "red" || button.Hover == nil || button.Hover["background"] != "" || button.Focus["color"] != "blue" {
		t.Fatal(button.Style, button.Hover, button.Focus)
	}
}

func TestStylesThemeAndFont(t *testing.T) {
	text := &Node{Tag: "#text", Text: "text"}
	button := &Node{Tag: "button", Children: []*Node{text}}
	root := &Node{Tag: "body", Children: []*Node{button}}
	css := ":root{" + strings.Repeat("--palette:red;", 300) + `--vscode-editor-font-size:13px;--mono:"Go Mono", monospace;}
	body{font:italic 600 var(--vscode-editor-font-size)/1.5 var(--mono);letter-spacing:1px;stroke:currentColor}
	button{font-size:18px;font:inherit;font-weight:500}`
	ApplyStyles(root, css, nil, 500)
	for k, v := range map[string]string{"font-family": `"Go Mono", monospace`, "font-size": "13px", "font-weight": "500", "font-style": "italic", "line-height": "1.5", "letter-spacing": "1px", "stroke": "currentColor"} {
		if text.Style[k] != v {
			t.Errorf("%s: got %q, want %q", k, text.Style[k], v)
		}
	}
	ApplyStyles(root, css+`button {font: bold .62rem / 1.15 system-ui}`, nil, 500)
	if text.Style["font-weight"] != "bold" || text.Style["font-size"] != ".62rem" || text.Style["line-height"] != "1.15" || text.Style["font-style"] != "normal" {
		t.Fatal(text.Style)
	}
}

func BenchmarkApplyStyles(b *testing.B) {
	root := &Node{Tag: "section", Attr: map[string]string{"class": "panel"}}
	for range 1000 {
		root.Children = append(root.Children, &Node{Tag: "article", Attr: map[string]string{"class": "row"}})
	}
	const css = ".panel {--line:#333;color:#fff}.panel > .row {display:flex; gap:6px; border-bottom:1px solid var(--line)}"
	b.ReportAllocs()
	for b.Loop() {
		ApplyStyles(root, css, nil, 500)
	}
}

func TestStyleBounds(t *testing.T) {
	n := &Node{Tag: "div"}
	for _, invalid := range []string{
		"div:not(" + strings.Repeat(".skip,", 16) + ".end)",
		"div:not(:not(.ok))", "div:not()", "div:not(.a > .b)",
		"div:is(div, :unknown)", "div:is(div,)", "div:has(*)",
		"div" + strings.Repeat(":first-child", 33),
	} {
		ApplyStyles(n, invalid+"{color:red} div{margin:1px}", nil, 800)
		if n.Style["color"] != "" || n.Style["margin"] != "1px" {
			t.Fatalf("%s: %v", invalid, n.Style)
		}
	}
	ApplyStyles(n, ":root{"+strings.Repeat("--x:1;", 2048)+"color:red}", nil, 800)
	if n.Style["color"] != "" {
		t.Fatal("unbounded theme rule")
	}
	for _, css := range []string{
		`div {--a:var(--b);--b:var(--a);color:var(--a,#00f)}`,
		`div {color:var(--a,#00f)} #x > {color:red} div{background:`,
		"div {--a:" + strings.Repeat("a", 16384) + ";--b:var(--a)var(--a);color:var(--b,#00f)}",
	} {
		ApplyStyles(n, css, nil, 800)
		if n.Style["color"] != "#00f" {
			t.Fatalf("unexpected color %q", n.Style["color"])
		}
	}
	ApplyStyles(n, strings.Repeat("div{color:red}", 50000), nil, 500)
	if len(n.Style) != 0 {
		t.Fatal(n.Style)
	}
}
