package vuepage

import (
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/gofont/gomediumitalic"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/gomonobolditalic"
	"golang.org/x/image/font/gofont/gomonoitalic"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/gofont/gosmallcaps"
	"golang.org/x/image/font/gofont/gosmallcapsitalic"
)

// The Go faces in the desktop font picker are bundled, not installed on the
// system. Only these assets can be served, never files from the host OS.
var bundledFonts = map[string][]byte{
	"goregular.ttf":         goregular.TTF,
	"goitalic.ttf":          goitalic.TTF,
	"gobold.ttf":            gobold.TTF,
	"gobolditalic.ttf":      gobolditalic.TTF,
	"gomedium.ttf":          gomedium.TTF,
	"gomediumitalic.ttf":    gomediumitalic.TTF,
	"gomono.ttf":            gomono.TTF,
	"gomonoitalic.ttf":      gomonoitalic.TTF,
	"gomonobold.ttf":        gomonobold.TTF,
	"gomonobolditalic.ttf":  gomonobolditalic.TTF,
	"gosmallcaps.ttf":       gosmallcaps.TTF,
	"gosmallcapsitalic.ttf": gosmallcapsitalic.TTF,
}
