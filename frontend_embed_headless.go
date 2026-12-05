//go:build headless

//declscope:namespace main

package main

import "io/fs"

func loadFrontendAssets() (fs.FS, error) {
	return nil, nil
}
