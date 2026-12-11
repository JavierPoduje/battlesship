// Package web embeds the built web client (web/dist) into the Go binary, so
// one artifact serves both the terminal and the browser.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built client. It holds only a .gitkeep until `make web`
// has run; the HTTP server handles that case with a clear message.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a literal embedded path; this cannot fail.
	}
	return sub
}
