//declscope:namespace restore

//go:build unix

package usecase

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func verifyMountRootOwnership(info fs.FileInfo) error {
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("mount root directory has overly permissive mode %o", info.Mode().Perm())
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("unable to verify mount root owner")
	}
	if int(st.Uid) != os.Getuid() {
		return fmt.Errorf("mount root is not owned by current user")
	}
	return nil
}
