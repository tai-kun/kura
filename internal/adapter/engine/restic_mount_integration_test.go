//go:build linux

//declscope:namespace restic

package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func TestResticEngine_RealFuseMountAndUnmount(t *testing.T) {
	resticBin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic binary not found in PATH")
	}
	if _, err := exec.LookPath("fusermount3"); err != nil {
		if _, err2 := exec.LookPath("fusermount"); err2 != nil {
			t.Skip("fusermount3/fusermount not found in PATH")
		}
	}
	fuseDev, err := os.OpenFile("/dev/fuse", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("/dev/fuse not accessible in this environment: %v", err)
	}
	_ = fuseDev.Close()

	// Arrange
	dir := t.TempDir()
	repoDir := filepath.Join(dir, "repo")
	srcDir := filepath.Join(dir, "src")
	mountDir := filepath.Join(dir, "mnt")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	srcFile := filepath.Join(srcDir, "mounted.txt")
	if err := os.WriteFile(srcFile, []byte("fuse mount verified\n"), 0o600); err != nil {
		t.Fatalf("write mounted.txt: %v", err)
	}
	pwHelper := filepath.Join(dir, "pw.sh")
	if err := os.WriteFile(pwHelper, []byte("#!/bin/sh\nprintf 'fuse-test-passphrase-2026'\n"), 0o700); err != nil {
		t.Fatalf("write pw helper: %v", err)
	}

	eng := NewResticEngine(resticBin)
	eng.SetRuntimeDir(filepath.Join(dir, "runtime"))
	spec := port.RepoSpec{URI: repoDir}
	passCmd := []string{pwHelper}
	ctx := context.Background()

	if err := eng.Init(ctx, spec, passCmd); err != nil {
		t.Fatalf("real restic init: %v", err)
	}
	if _, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{srcFile},
	}, nil); err != nil {
		t.Fatalf("real restic backup: %v", err)
	}

	// Act
	unmount, err := eng.Mount(ctx, spec, passCmd, mountDir)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "operation not permitted") ||
			strings.Contains(strings.ToLower(err.Error()), "permission denied") ||
			strings.Contains(strings.ToLower(err.Error()), "fusermount") {
			t.Skipf("FUSE mount unavailable in sandbox container: %v", err)
		}
		t.Fatalf("real restic Mount: %v", err)
	}

	mountedFile := filepath.Join(mountDir, "snapshots", "latest", strings.TrimPrefix(srcFile, string(os.PathSeparator)))
	gotBytes, readErr := os.ReadFile(mountedFile)
	unmountErr := unmount()

	// Assert
	if readErr != nil {
		t.Fatalf("read file from real FUSE mount %s: %v", mountedFile, readErr)
	}
	if string(gotBytes) != "fuse mount verified\n" {
		t.Fatalf("unexpected mounted file content: %q", gotBytes)
	}
	if unmountErr != nil {
		t.Fatalf("real FUSE unmount failed: %v", unmountErr)
	}
}
