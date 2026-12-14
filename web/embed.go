// Package web embeds the built frontend (web/dist) into the Go binary.
//
// Run `make web` (or `npm run build` in this directory) before `go build` to
// include the UI. Without a build, dist/ only holds a placeholder and the
// server shows a short "UI not built" page instead.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built frontend rooted at dist/.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // unreachable: "dist" is a valid embedded directory
	}
	return sub
}
