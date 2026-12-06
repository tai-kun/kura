//go:build linux && !headless

package wailsapp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallLinuxDesktopIcon(t *testing.T) {
	dataHome := t.TempDir()
	fakePNG := []byte("\x89PNG\r\n\x1a\nfake")

	installLinuxDesktopIcon(dataHome, "/opt/kura/bin/kura", fakePNG)

	iconPath := filepath.Join(dataHome, "icons", "hicolor", "512x512", "apps", "app.kura.backup.png")
	gotIcon, err := os.ReadFile(iconPath)
	if err != nil {
		t.Fatalf("read installed icon: %v", err)
	}
	if !bytes.Equal(gotIcon, fakePNG) {
		t.Fatalf("icon bytes mismatch: got %q, want %q", gotIcon, fakePNG)
	}

	desktopPath := filepath.Join(dataHome, "applications", "app.kura.backup.desktop")
	gotDesktop, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatalf("read installed desktop entry: %v", err)
	}
	text := string(gotDesktop)
	for _, want := range []string{
		"Exec=/opt/kura/bin/kura",
		"Icon=app.kura.backup",
		"StartupWMClass=app.kura.backup",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("desktop entry missing %q:\n%s", want, text)
		}
	}

	custom := []byte("[Desktop Entry]\nName=Custom Kura\n")
	if err := os.WriteFile(desktopPath, custom, 0o600); err != nil {
		t.Fatalf("write custom desktop entry: %v", err)
	}
	installLinuxDesktopIcon(dataHome, "/other/kura", fakePNG)
	after, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatalf("re-read desktop entry: %v", err)
	}
	if !bytes.Equal(after, custom) {
		t.Fatalf("expected existing desktop entry to be preserved, got %q", after)
	}
}
