//go:build linux || darwin

package platform

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

//declscope:shared
func resolveCurrentExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	return exe, nil
}

//declscope:shared
func atomicReplaceExecutable(targetExe, srcPath string) error {
	targetExe = strings.TrimSuffix(targetExe, " (deleted)")
	if resolved, err := filepath.EvalSymlinks(targetExe); err == nil {
		targetExe = resolved
	}
	targetMode := os.FileMode(0o755)
	if info, err := os.Stat(targetExe); err == nil {
		perm := info.Mode().Perm()
		if perm&0o100 != 0 {
			targetMode = perm
		}
	}

	dir := filepath.Dir(targetExe)
	tmp, err := os.CreateTemp(dir, ".kura-upgrade-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	in, err := os.Open(srcPath) //nolint:gosec // verified upgrade binary in 0700 staging dir
	if err != nil {
		_ = tmp.Close()
		return err
	}
	defer func() { _ = in.Close() }()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(targetMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetExe); err != nil {
		return fmt.Errorf("replace executable %s: %w", targetExe, err)
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // parent directory of target executable for fsync
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

//declscope:shared
func startDetachedExecutable(bin string, args ...string) error {
	cmd := exec.Command(bin, args...) //nolint:gosec // restarting verified self-executable or fixed system launcher
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
