// Package web carries the built web app inside the server binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Files returns the built app, or nil if it hasn't been built.
func Files() fs.FS {
	f, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(f, "index.html"); err != nil {
		return nil
	}
	return f
}
