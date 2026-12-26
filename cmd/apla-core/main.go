// Command apla-core serves one authenticated parent connection over stdin/stdout.
package main

import (
	"io"
	"log"
	"os"

	"aplaresearch/internal/core"
	"aplaresearch/internal/store"
)

type stdio struct {
	io.ReadCloser
	io.Writer
}

func main() {
	s, err := store.Open()
	if err != nil {
		log.Fatal(err)
	}
	if err = core.Serve(stdio{os.Stdin, os.Stdout}, s); err != nil {
		log.Fatal(err)
	}
}
