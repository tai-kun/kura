//declscope:namespace backup

package usecase

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/engine"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
)

func TestBackupUseCase_RealResticAndRcloneAutoInitAndBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script password helper runs on Unix")
	}
	resticBin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic binary not found in PATH")
	}
	rcloneBin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone binary not found in PATH")
	}

	// Arrange
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "hello.txt"), []byte("kura integration payload\n"), 0o600); err != nil {
		t.Fatalf("write src file: %v", err)
	}

	rcloneCfg := filepath.Join(dir, "rclone.conf")
	if err := os.WriteFile(rcloneCfg, []byte("[kura-local-remote]\ntype = local\n"), 0o600); err != nil {
		t.Fatalf("write rclone.conf: %v", err)
	}

	dbusMarker := filepath.Join(dir, "dbus-env.txt")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/kura-test-dbus")

	// Fake kura binary that verifies DBUS_SESSION_BUS_ADDRESS propagation and prints the repo password.
	fakeKura := filepath.Join(dir, "fake-kura.sh")
	script := "#!/bin/sh\nprintf '%s' \"$DBUS_SESSION_BUS_ADDRESS\" > \"" + dbusMarker + "\"\nprintf '%s' 'integration-strong-passphrase-2026'\n"
	if err := os.WriteFile(fakeKura, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake kura: %v", err)
	}

	repoDir := filepath.Join(dir, "gdrive-repo")
	p := config.NewLocalFirstProfile("integ", "Integration", []string{srcDir}, filepath.Join(dir, "primary-repo"), "", "")
	p.EmbedConfigInRepo = false
	secondary := p.Targets[0]
	secondary.ID = "gdrive"
	secondary.Type = "gdrive"
	secondary.Primary = false
	secondary.PasswordKeyringKey = "kura:profile:integ:gdrive"
	secondary.Options = map[string]any{
		"rclone_remote": "kura-local-remote",
		"repo_subpath":  repoDir,
	}
	p.Targets = append(p.Targets, secondary)

	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{p}

	eng := engine.NewResticEngine(resticBin)
	eng.SetRclonePath(rcloneBin)
	eng.SetRuntimeDir(filepath.Join(dir, "runtime"))
	reg := destination.NewRegistry(
		destination.NewLocalProvider(nil),
		destination.NewGDriveProvider(rcloneCfg),
	)
	hist := &memHistoryStore{}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: cfg},
		History:     hist,
		Registry:    reg,
		Engine:      eng,
		Locker:      stubLocker{},
		Inspector:   stubInspector{host: "test-host"},
		BinaryPath:  fakeKura,
	})

	// Act: repoDir is uninitialized; RunBackup must auto-init via real restic + real rclone and complete backup.
	rec, err := uc.RunBackup(context.Background(), "integ", "gdrive", domain.TriggerManual)

	// Assert
	if err != nil {
		t.Fatalf("RunBackup against uninitialized rclone target failed: %v", err)
	}
	if rec.Status != domain.RunStatusSuccess {
		t.Fatalf("expected success status, got %s (err=%s)", rec.Status, rec.ErrorCode)
	}
	if rec.SnapshotID == "" {
		t.Fatal("expected non-empty snapshot ID from real restic backup")
	}
	gotDBus, err := os.ReadFile(dbusMarker)
	if err != nil {
		t.Fatalf("read dbus marker: %v", err)
	}
	if strings.TrimSpace(string(gotDBus)) != "unix:path=/tmp/kura-test-dbus" {
		t.Fatalf("expected DBUS_SESSION_BUS_ADDRESS propagated to password helper, got %q", gotDBus)
	}

	provider, ok := reg.Get("gdrive")
	if !ok || provider == nil {
		t.Fatal("gdrive provider missing")
	}
	spec, err := provider.ResolveRepo(context.Background(), secondary)
	if err != nil {
		t.Fatalf("ResolveRepo: %v", err)
	}
	snaps, err := eng.Snapshots(context.Background(), spec, []string{fakeKura, "password-helper", "--key", secondary.PasswordKeyringKey}, nil)
	if err != nil {
		t.Fatalf("real restic snapshots: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("expected 1 snapshot in auto-initialized rclone repo, got %d", len(snaps))
	}
}
