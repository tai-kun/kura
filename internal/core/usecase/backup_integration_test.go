//declscope:namespace backup

package usecase

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/engine"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func buildCrossPlatformPasswordHelper(t *testing.T, dir, dbusMarker string) string {
	t.Helper()
	srcDir := filepath.Join(dir, "pw-helper-src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir pw-helper-src: %v", err)
	}
	mainGo := `package main

import (
	"fmt"
	"os"
)

func main() {
	_ = os.WriteFile(` + strconv.Quote(dbusMarker) + `, []byte(os.Getenv("DBUS_SESSION_BUS_ADDRESS")), 0o600)
	_, _ = fmt.Fprint(os.Stdout, "line1-multiline-passphrase\nline2-2026-pqc\nline3-kura")
}
`
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(mainGo), 0o600); err != nil {
		t.Fatalf("write pw helper main.go: %v", err)
	}
	binPath := filepath.Join(dir, "pw-helper")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", binPath, filepath.Join(srcDir, "main.go")) //nolint:gosec // compiles tiny test helper in temp dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build pw helper: %v\n%s", err, out)
	}
	return binPath
}

func TestBackupUseCase_RealResticAndRcloneFullLifecycle(t *testing.T) {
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
	srcFile := filepath.Join(srcDir, "hello.txt")
	if err := os.WriteFile(srcFile, []byte("kura integration payload v1\n"), 0o600); err != nil {
		t.Fatalf("write src file: %v", err)
	}

	rcloneCfg := filepath.Join(dir, "rclone.conf")
	rcloneConfBody := "[kura-local-base]\ntype = local\n\n[kura-local-remote]\ntype = alias\nremote = kura-local-base:" + filepath.Clean(dir) + "\n"
	if err := os.WriteFile(rcloneCfg, []byte(rcloneConfBody), 0o600); err != nil {
		t.Fatalf("write rclone.conf: %v", err)
	}

	dbusMarker := filepath.Join(dir, "dbus-env.txt")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/kura-test-dbus")

	pwHelper := buildCrossPlatformPasswordHelper(t, dir, dbusMarker)

	p := config.NewLocalFirstProfile("integ", "Integration", []string{srcDir}, filepath.Join(dir, "primary-repo"), "", "")
	p.EmbedConfigInRepo = false
	secondary := p.Targets[0]
	secondary.ID = "gdrive"
	secondary.Type = "gdrive"
	secondary.Primary = false
	secondary.PasswordKeyringKey = "kura:profile:integ:gdrive"
	secondary.Options = map[string]any{
		"rclone_remote": "kura-local-remote",
		"repo_subpath":  "gdrive-repo",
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
	mirror := engine.NewRcloneMirror(rcloneBin)
	cfgStore := &memConfigStore{cfg: cfg}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: cfgStore,
		History:     hist,
		Registry:    reg,
		Engine:      eng,
		Mirror:      mirror,
		Locker:      stubLocker{},
		Inspector:   stubInspector{host: "test-host"},
		BinaryPath:  pwHelper,
	})

	// Act 1: first backup to local primary repo must auto-init and succeed.
	rec1, err := uc.RunBackup(context.Background(), "integ", "local", domain.TriggerManual)
	if err != nil {
		t.Fatalf("first local RunBackup failed: %v (detail=%q, rec=%+v)", err, rec1.DetailLog, rec1)
	}
	if rec1.Status != domain.RunStatusSuccess || rec1.SnapshotID == "" {
		t.Fatalf("unexpected first backup record: %+v", rec1)
	}

	gotDBus, err := os.ReadFile(dbusMarker)
	if err != nil {
		t.Fatalf("read dbus marker: %v", err)
	}
	if strings.TrimSpace(string(gotDBus)) != "unix:path=/tmp/kura-test-dbus" {
		t.Fatalf("expected DBUS_SESSION_BUS_ADDRESS propagated to password helper, got %q", gotDBus)
	}

	// Act 2: modify file, run second local backup + check, then mirror local repo to gdrive via rclone sync.
	if err := os.WriteFile(srcFile, []byte("kura integration payload v2\n"), 0o600); err != nil {
		t.Fatalf("update src file: %v", err)
	}
	rec2, err := uc.RunBackup(context.Background(), "integ", "local", domain.TriggerManual)
	if err != nil {
		t.Fatalf("second local RunBackup failed: %v (detail=%q, rec=%+v)", err, rec2.DetailLog, rec2)
	}
	if rec2.Status != domain.RunStatusSuccess || rec2.SnapshotID == "" || rec2.SnapshotID == rec1.SnapshotID {
		t.Fatalf("unexpected second backup record: %+v", rec2)
	}

	checkRec, err := uc.RunMaintenance(context.Background(), "integ", "local", "check", domain.TriggerManual)
	if err != nil || checkRec.Status != domain.RunStatusSuccess {
		t.Fatalf("real restic check failed: rec=%+v err=%v", checkRec, err)
	}

	syncRec, err := uc.RunBackup(context.Background(), "integ", "gdrive", domain.TriggerManual)
	if err != nil || syncRec.Status != domain.RunStatusSuccess || syncRec.Operation != domain.RunOpSync {
		t.Fatalf("gdrive mirror sync failed: rec=%+v err=%v", syncRec, err)
	}
	if syncRec.FilesNew <= 0 || syncRec.BytesAdded <= 0 || syncRec.BytesProcessed <= 0 {
		t.Fatalf("expected non-zero sync stats in RunRecord, got %+v", syncRec)
	}

	// Act 3: disaster-recovery pull from gdrive mirror into a fresh local repo, then list snapshots & restore locally.
	restoreUC := NewRestoreUseCase(cfgStore, hist, reg, eng, nil, pwHelper, filepath.Join(dir, "mounts"))
	restoreUC.SetMirror(mirror)
	drLocalRepo := filepath.Join(dir, "dr-pulled-repo")
	if _, err := restoreUC.PullFromMirror(context.Background(), "integ", "gdrive", drLocalRepo); err != nil {
		t.Fatalf("PullFromMirror failed: %v", err)
	}

	drSpec := port.RepoSpec{URI: drLocalRepo}
	passCmd := []string{pwHelper, "password-helper", "--key", p.Targets[0].PasswordKeyringKey}
	snaps, err := eng.Snapshots(context.Background(), drSpec, passCmd, nil)
	if err != nil {
		t.Fatalf("real restic snapshots on pulled repo: %v", err)
	}
	if len(snaps) != 2 {
		t.Fatalf("expected 2 snapshots in pulled repo, got %d", len(snaps))
	}

	restoreDir := filepath.Join(dir, "restored")
	if err := eng.Restore(context.Background(), drSpec, domain.RestoreRequest{
		PasswordCmd: passCmd,
		SnapshotID:  rec2.SnapshotID,
		TargetDir:   restoreDir,
	}, nil); err != nil {
		t.Fatalf("real restic restore: %v", err)
	}

	// Assert restored file matches v2 payload byte-for-byte across Linux/macOS/Windows path layouts.
	var restoredPath string
	_ = filepath.WalkDir(restoreDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr == nil && !d.IsDir() && d.Name() == "hello.txt" {
			restoredPath = path
		}
		return nil
	})
	if restoredPath == "" {
		t.Fatalf("restored hello.txt not found under %s", restoreDir)
	}
	restoredBytes, err := os.ReadFile(restoredPath)
	if err != nil {
		t.Fatalf("read restored file %s: %v", restoredPath, err)
	}
	if string(restoredBytes) != "kura integration payload v2\n" {
		t.Fatalf("unexpected restored content: %q", restoredBytes)
	}
}
