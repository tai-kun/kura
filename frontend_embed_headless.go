//go:build headless

package main

import "io/fs"

func loadFrontendAssets() (fs.FS, error) {
	return nil, nil
}
