package main

import (
	"context"
	"flag"
	"log"
	"os"
	"runtime/debug"

	"aplaresearch/pages"
	"gioui.org/app"
	"gioui.org/op"
)

func main() {
	// Large font tables and the active text layout raise the heap baseline.
	// Leave less room for transient glyph and document buffers between GCs.
	if _, set := os.LookupEnv("GOGC"); !set {
		debug.SetGCPercent(50)
	}
	go func() {
		if err := run(); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run() error {
	target := flag.String("ssh", "", "connect to an SSH core or prompt for sign-in ([user@]host[:port])")
	flag.Parse()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := new(app.Window)
	w.Option(app.Title("AplaResearch"), app.Size(1160, 700), app.MinSize(920, 530))
	desktop := pages.New(ctx, *target, w.Invalidate)
	defer desktop.Close()
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.ViewEvent:
			desktop.ViewEvent(w, e)
			desktop.ProcessHostCalls()
		case app.FrameEvent:
			desktop.Layout(app.NewContext(&ops, e))
			e.Frame(&ops)
		default:
			desktop.ProcessHostCalls()
		}
	}
}
