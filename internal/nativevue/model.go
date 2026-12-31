// Package nativevue runs self-contained Vue components on a Gio surface.
package nativevue

import "github.com/solosw/AplaResearch/sdk/gopage"

// Node is an immutable view of a mounted element. IDs survive Vue patches.
type Node struct {
	Grid        *gopage.Grid `json:"-"`
	ID          int
	Edit        uint64
	Tag, Text   string
	Attr        map[string]string
	Children    []*Node
	Style       map[string]string
	Hover       map[string]string `json:"-"`
	Focus       map[string]string `json:"-"`
	Events      map[string]bool
	before      *Node
	parentHover map[string]string
	trackHover  bool
}

type Event struct {
	session                string
	ID                     int
	Edit                   uint64
	Type, Value, Key, Mods string
	Checked                bool
	X, Y                   float64
}
