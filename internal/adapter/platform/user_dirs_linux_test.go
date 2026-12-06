//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseXDGUserDirs(t *testing.T) {
	home := "/home/alice"
	content := `
# XDG user directories
XDG_DESKTOP_DIR="$HOME/デスクトップ"
XDG_DOWNLOAD_DIR="${HOME}/ダウンロード"
XDG_DOCUMENTS_DIR="$HOME/ドキュメント"
XDG_PICTURES_DIR="/mnt/storage/Pictures"
XDG_TEMPLATES_DIR="$HOME/Templates"
`
	got := parseXDGUserDirs(content, home)

	want := map[string]string{
		"desk": "/home/alice/デスクトップ",
		"dl":   "/home/alice/ダウンロード",
		"docs": "/home/alice/ドキュメント",
		"pics": "/mnt/storage/Pictures",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for id, expected := range want {
		if got[id] != expected {
			t.Fatalf("got[%q] = %q, want %q", id, got[id], expected)
		}
	}
}

func TestParseXDGUserDirsIgnoresDisabledHomeSentinel(t *testing.T) {
	home := "/home/alice"
	content := `XDG_DESKTOP_DIR="$HOME"`
	got := parseXDGUserDirs(content, home)
	if _, exists := got["desk"]; exists {
		t.Fatalf("expected disabled $HOME sentinel to be ignored, got %q", got["desk"])
	}
}

func TestResolvePresetFoldersUsesXDGConfigHome(t *testing.T) {
	tmpHome := t.TempDir()
	tmpCfg := filepath.Join(tmpHome, ".config")
	if err := os.MkdirAll(tmpCfg, 0o700); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	content := `
XDG_DOCUMENTS_DIR="$HOME/ドキュメント"
XDG_PICTURES_DIR="/data/shared/Pictures"
XDG_DESKTOP_DIR="$HOME"
`
	if err := os.WriteFile(filepath.Join(tmpCfg, "user-dirs.dirs"), []byte(content), 0o600); err != nil {
		t.Fatalf("write user-dirs.dirs: %v", err)
	}
	t.Setenv("HOME", tmpHome)
	t.Setenv("XDG_CONFIG_HOME", tmpCfg)

	presets := ResolvePresetFolders()
	byID := make(map[string]string, len(presets))
	for _, p := range presets {
		byID[p.ID] = p.Path
	}

	if byID["docs"] != "~/ドキュメント" {
		t.Fatalf("docs = %q, want ~/ドキュメント", byID["docs"])
	}
	if byID["pics"] != "/data/shared/Pictures" {
		t.Fatalf("pics = %q, want /data/shared/Pictures", byID["pics"])
	}
	if byID["desk"] != "~/Desktop" {
		t.Fatalf("desk = %q, want ~/Desktop fallback when disabled", byID["desk"])
	}
	if byID["dl"] != "~/Downloads" {
		t.Fatalf("dl = %q, want ~/Downloads fallback", byID["dl"])
	}
	if byID["proj"] != "~/Projects" {
		t.Fatalf("proj = %q, want ~/Projects", byID["proj"])
	}
}
