//go:build !headless

//declscope:namespace main

package main

import (
	"embed"
	"io/fs"
)

//go:embed all:frontend/dist
var embeddedFrontend embed.FS

func loadFrontendAssets() (fs.FS, error) {
	return fs.Sub(embeddedFrontend, "frontend/dist")
}
