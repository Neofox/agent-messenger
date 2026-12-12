//go:build dashboard

// Package web embeds a production dashboard build.
package web

import (
	"embed"
	"io/fs"
)

//go:embed dist/index.html dist
var bundle embed.FS

// Assets returns the site rooted at Vite's output directory.
func Assets() (fs.FS, error) {
	return fs.Sub(bundle, "dist")
}
