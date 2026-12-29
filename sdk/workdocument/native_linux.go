package workdocument

import (
	"os"
)

// Linux runs only the SSH core, never the native desktop.
func safeHandle(*os.File, os.FileInfo) bool { return true }
func markRemote(string) error               { return nil }
func launch(string) error                   { return os.ErrInvalid }
