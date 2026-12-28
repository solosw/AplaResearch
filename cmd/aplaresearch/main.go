package main

import (
	"context"
	"flag"
	"log"
	"os"

	"aplaresearch/pages"
	"gioui.org/app"
	"gioui.org/op"
)

func main() {
	go func() {
		if err := run(); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run() error {
	target := flag.String("ssh", "", "open the SSH sign-in form for a remote core ([user@]host[:port])")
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
		case app.FrameEvent:
			desktop.Layout(app.NewContext(&ops, e))
			e.Frame(&ops)
		}
	}
}
