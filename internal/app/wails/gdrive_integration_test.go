//declscope:namespace services

package wailsapp

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
)

func TestSystemService_StartGDriveOAuthCancelsRealRcloneProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake xdg-open browser helper runs on Unix")
	}
	rcloneBin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone binary not found in PATH")
	}
	if probe, err := net.Listen("tcp", "127.0.0.1:53682"); err != nil {
		t.Skipf("port 127.0.0.1:53682 already in use: %v", err)
	} else {
		_ = probe.Close()
	}

	// Arrange
	dir := t.TempDir()
	openedLog := filepath.Join(dir, "opened-urls.log")
	fakeBinDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBinDir, 0o700); err != nil {
		t.Fatalf("mkdir fakeBinDir: %v", err)
	}
	xdgScript := "#!/bin/sh\nprintf '%s\\n' \"$1\" >> \"" + openedLog + "\"\n"
	for _, opener := range []string{"xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(fakeBinDir, opener), []byte(xdgScript), 0o700); err != nil {
			t.Fatalf("write fake %s: %v", opener, err)
		}
	}
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Binaries.RclonePath = rcloneBin
	cfgStore := &memConfig{cfg: cfg, path: filepath.Join(dir, "config.toml")}
	svc := NewSystemService(cfgStore, nil, nil, nil, nil, nil, nil, filepath.Join(dir, "rclone.conf"), "0.3.0")

	waitForLineCount := func(want int) []string {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			raw, readErr := os.ReadFile(openedLog) //nolint:gosec // temp file in test dir
			if readErr == nil {
				trimmed := strings.TrimSpace(string(raw))
				if trimmed != "" {
					lines := strings.Split(trimmed, "\n")
					if len(lines) >= want {
						return lines
					}
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %d real rclone authorize browser launches", want)
		return nil
	}

	// Act: start real rclone #1 (holds 127.0.0.1:53682), then start real rclone #2 which must cancel #1 and bind 53682.
	firstErrCh := make(chan error, 1)
	go func() {
		firstErrCh <- svc.StartGDriveOAuth(context.Background(), "kura-gdrive", "", "")
	}()
	waitForLineCount(1)

	secondCtx, cancelSecond := context.WithCancel(context.Background())
	secondErrCh := make(chan error, 1)
	go func() {
		secondErrCh <- svc.StartGDriveOAuth(secondCtx, "kura-gdrive", "", "")
	}()

	lines := waitForLineCount(2)
	cancelSecond()

	firstErr := <-firstErrCh
	secondErr := <-secondErrCh

	// Assert
	if firstErr == nil {
		t.Fatal("expected first real rclone authorize to be canceled")
	}
	if secondErr == nil {
		t.Fatal("expected canceled second real rclone authorize to return context error")
	}
	if strings.Contains(secondErr.Error(), "address already in use") {
		t.Fatalf("second real rclone authorize hit port 53682 conflict: %v", secondErr)
	}
	if !strings.HasPrefix(lines[0], "http://127.0.0.1:53682/auth") || !strings.HasPrefix(lines[1], "http://127.0.0.1:53682/auth") {
		t.Fatalf("expected both real rclone runs to bind loopback auth server, got %v", lines)
	}
}
