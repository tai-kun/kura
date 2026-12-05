//declscope:namespace restic

//go:build unix

package engine

import (
	"os"
	"syscall"
)

func pathDeviceID(p string) (uint64, bool) {
	info, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}
