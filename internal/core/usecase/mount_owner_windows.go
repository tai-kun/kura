//declscope:namespace restore

//go:build windows

package usecase

import "io/fs"

func verifyMountRootOwnership(_ fs.FileInfo) error {
	return nil
}
