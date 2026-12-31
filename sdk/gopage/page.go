// Package gopage describes native controls emitted by an external Go plugin.
// The host owns input drafts, rendering and the lifetime of each session.
package gopage

// Config binds the page to the registering plugin's methods. Poll must end in
// .poll so it does not prevent the plugin from receiving user input.
type Config struct {
	Method string `json:"method"`
	Poll   string `json:"poll"`
	Ping   string `json:"ping"`
	Close  string `json:"close"`
	CSS    string `json:"css,omitempty"`
}

// Request carries a page action or a focused cell grid event. Fields are sent only on
// explicit submission or a click. They are indexed by stable input IDs.
type Request struct {
	Session string         `json:"session,omitempty"`
	Type    string         `json:"type"`
	ID      int            `json:"id,omitempty"`
	Key     string         `json:"key,omitempty"`
	Mods    string         `json:"mods,omitempty"`
	X       int            `json:"x,omitempty"`
	Y       int            `json:"y,omitempty"`
	Value   string         `json:"value,omitempty"`
	Fields  map[int]string `json:"fields,omitempty"`
	After   int64          `json:"after,omitempty"`
}

// Frame contains a complete control tree when the display changes. Revision
// orders trees across concurrent polls and actions. Only polls advance After.
type Frame struct {
	Session  string `json:"session,omitempty"`
	Root     *Node  `json:"root,omitempty"`
	After    int64  `json:"after,omitempty"`
	Revision uint64 `json:"revision,omitempty"`
	Done     bool   `json:"done,omitempty"`
	Clear    []int  `json:"clear,omitempty"`
	Badge    *Badge `json:"badge,omitempty"`
}

type Badge struct {
	State     string `json:"state,omitempty"`
	Increment int    `json:"increment,omitempty"`
	Reset     bool   `json:"reset,omitempty"`
}

// Grid is a fixed-pitch viewport. Positions are zero-based. The renderer
// reports the available cell dimensions as a resize event.
type Grid struct {
	Cols   int     `json:"cols"`
	Rows   int     `json:"rows"`
	Lines  [][]Run `json:"lines"`
	Cursor *Cursor `json:"cursor,omitempty"`
	Mouse  bool    `json:"mouse,omitempty"`
}

type Cursor struct {
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Shape string `json:"shape,omitempty"`
}

// Run contains single-cell runes (Width 1), or a single grapheme
// occupying two cells (Width 2) or one cell (Width 0).
type Run struct {
	Text      string `json:"t"`
	Width     int    `json:"w,omitempty"`
	FG        string `json:"fg,omitempty"`
	BG        string `json:"bg,omitempty"`
	Bold      bool   `json:"b,omitempty"`
	Italic    bool   `json:"i,omitempty"`
	Underline bool   `json:"u,omitempty"`
	Strike    bool   `json:"s,omitempty"`
}

// Node contains literal text, a grid or children. Give inputs, buttons and scroll
// containers distinct positive IDs that remain stable across frames.
type Node struct {
	Grid     *Grid             `json:"grid,omitempty"`
	ID       int               `json:"id,omitempty"`
	Tag      string            `json:"tag"`
	Text     string            `json:"text,omitempty"`
	Attr     map[string]string `json:"attr,omitempty"`
	Children []*Node           `json:"children,omitempty"`
}
