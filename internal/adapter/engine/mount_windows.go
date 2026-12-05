//declscope:namespace restic

//go:build windows

package engine

func pathDeviceID(_ string) (uint64, bool) {
	return 0, false
}
