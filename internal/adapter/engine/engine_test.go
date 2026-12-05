//declscope:namespace restic

package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func TestParseRcloneVersionPQTLS(t *testing.T) {
	// Arrange
	outModern := "rclone v1.72.1\n- os/type: linux\n- go/version: go1.25.1\n"
	outLegacy := "rclone v1.60.1-DEV\n- go/version: go1.19.8\n"

	// Act
	ver1, go1, pq1 := ParseRcloneVersion(outModern, "")
	_, _, pqDisabled := ParseRcloneVersion(outModern, "tlsmlkem=0")
	ver2, go2, pq2 := ParseRcloneVersion(outLegacy, "")

	// Assert
	if ver1 != "v1.72.1" || go1 != "go1.25.1" || !pq1 {
		t.Fatalf("expected PQ-TLS ready for go1.25.1, got ver=%q go=%q pq=%v", ver1, go1, pq1)
	}
	if pqDisabled {
		t.Fatalf("expected PQ-TLS disabled when GODEBUG=tlsmlkem=0")
	}
	if ver2 != "v1.60.1-DEV" || go2 != "go1.19.8" || pq2 {
		t.Fatalf("expected PQ-TLS false for go1.19.8, got ver=%q go=%q pq=%v", ver2, go2, pq2)
	}
}

func TestParseBackupNDJSONAndErrorClassification(t *testing.T) {
	// Arrange
	statusLine := `{"message_type":"status","percent_done":0.5,"total_bytes":1000,"bytes_done":500,"seconds_elapsed":10,"current_files":["/a/b.txt"]}`
	summaryLine := `{"message_type":"summary","files_new":3,"files_changed":1,"files_unmodified":2,"data_added":512,"total_bytes_processed":1000,"snapshot_id":"abc12345"}`

	// Act
	ev1, err1 := parseBackupNDJSONLine(statusLine)
	ev2, err2 := parseBackupNDJSONLine(summaryLine)
	lockErr := classifyResticError(nil, 11, "repository is already locked", os.ErrExist)
	netErr := classifyResticError(nil, 1, "HTTP 429 Too Many Requests", os.ErrDeadlineExceeded)

	// Assert
	if err1 != nil || ev1.kind != backupEventStatus || ev1.progress.Percent != 50 || ev1.progress.SpeedBps != 50 {
		t.Fatalf("unexpected status parse: %+v (err=%v)", ev1, err1)
	}
	if err2 != nil || ev2.kind != backupEventSummary || ev2.summary.SnapshotID != "abc12345" || ev2.summary.FilesNew != 3 {
		t.Fatalf("unexpected summary parse: %+v (err=%v)", ev2, err2)
	}
	if domain.ErrorCode(lockErr) != domain.ErrCodeEngineRepoLocked {
		t.Fatalf("expected repo locked code, got %v", lockErr)
	}
	if domain.ErrorCode(netErr) != domain.ErrCodeEngineTransient {
		t.Fatalf("expected transient code, got %v", netErr)
	}
}

func TestWriteGDriveRemoteIsolatedPermissions(t *testing.T) {
	// Arrange
	cfgPath := filepath.Join(t.TempDir(), "kura", "rclone.conf")

	// Act
	if err := WriteGDriveRemote(cfgPath, "kura-gdrive", `{"access_token":"tok"}`, "cid", "csec"); err != nil {
		t.Fatalf("WriteGDriveRemote failed: %v", err)
	}
	info, err := os.Stat(cfgPath)

	// Assert
	if err != nil {
		t.Fatalf("stat rclone.conf: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
}

func TestResticEngine_EndToEnd(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic binary not available")
	}

	// Arrange
	ctx := context.Background()
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "repo")
	srcDir := filepath.Join(tmp, "src")
	restoreDir := filepath.Join(tmp, "restored")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	fileA := filepath.Join(srcDir, "alpha.txt")
	if err := os.WriteFile(fileA, []byte("version-1"), 0o644); err != nil {
		t.Fatalf("write alpha.txt: %v", err)
	}

	eng := NewResticEngine("restic")
	spec := port.RepoSpec{URI: repoDir}
	passCmd := []string{"echo", "kura-integration-test-password"}

	// Act: init -> backup 1 -> modify -> backup 2 -> snapshots -> ls -> diff -> restore -> forget --dry-run -> prune -> check
	if err := eng.Init(ctx, spec, passCmd); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	b1, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{fileA},
		Tags:        []string{"profile:test"},
	}, nil)
	if err != nil || b1.SnapshotID == "" {
		t.Fatalf("Backup 1 failed: %+v err=%v", b1, err)
	}

	fileB := filepath.Join(srcDir, "beta.txt")
	if err := os.WriteFile(fileA, []byte("version-2-updated"), 0o644); err != nil {
		t.Fatalf("update alpha.txt: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("new-file"), 0o644); err != nil {
		t.Fatalf("write beta.txt: %v", err)
	}

	b2, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{fileA, fileB},
		Tags:        []string{"profile:test"},
	}, nil)
	if err != nil || b2.SnapshotID == "" {
		t.Fatalf("Backup 2 failed: %+v err=%v", b2, err)
	}

	snaps, err := eng.Snapshots(ctx, spec, passCmd, []string{"profile:test"})
	if err != nil || len(snaps) != 2 {
		t.Fatalf("Snapshots failed: len=%d err=%v", len(snaps), err)
	}

	files, err := eng.ListFiles(ctx, spec, passCmd, b2.SnapshotID)
	if err != nil || len(files) == 0 {
		t.Fatalf("ListFiles failed: len=%d err=%v", len(files), err)
	}

	diffs, err := eng.Diff(ctx, spec, passCmd, b1.SnapshotID, b2.SnapshotID)
	if err != nil || len(diffs) == 0 {
		t.Fatalf("Diff failed: diffs=%+v err=%v", diffs, err)
	}

	if err := eng.Restore(ctx, spec, domain.RestoreRequest{
		PasswordCmd: passCmd,
		SnapshotID:  b2.SnapshotID,
		TargetDir:   restoreDir,
	}, nil); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	forgetRes, err := eng.Forget(ctx, spec, domain.ForgetRequest{
		PasswordCmd: passCmd,
		Tags:        []string{"profile:test"},
		Retention: domain.RetentionConfig{
			GroupBy:      "tags",
			KeepLast:     1,
			MinKeepGuard: 1,
		},
		DryRun: true,
	})
	if err != nil || len(forgetRes.KeptSnapshots) != 1 || len(forgetRes.RemovedSnapshots) != 1 {
		t.Fatalf("Forget dry-run unexpected: %+v err=%v", forgetRes, err)
	}

	if err := eng.Prune(ctx, spec, passCmd); err != nil {
		t.Fatalf("Prune failed: %v", err)
	}

	chk, err := eng.Check(ctx, spec, domain.CheckRequest{
		PasswordCmd:    passCmd,
		ReadDataSubset: "1/1",
	})

	// Assert
	if err != nil || !chk.Passed {
		t.Fatalf("Check failed: %+v err=%v", chk, err)
	}
}

func TestBuildResticEnv_MinimizesBlastRadius(t *testing.T) {
	// Arrange
	t.Setenv("AWS_SECRET_ACCESS_KEY", "should-never-leak")
	t.Setenv("GITHUB_TOKEN", "ghp_secret_leak")
	spec := port.RepoSpec{
		URI: "/mnt/backup/repo",
		Env: map[string]string{"RCLONE_CONFIG": "/home/u/.config/kura/rclone.conf"},
	}

	// Act
	env := buildResticEnv(spec)

	// Assert (guard against vacuously true empty slice)
	if len(env) == 0 {
		t.Fatalf("expected non-empty env slice")
	}
	foundRepo := false
	for _, kv := range env {
		if kv == "RESTIC_REPOSITORY=/mnt/backup/repo" {
			foundRepo = true
		}
		if kv == "AWS_SECRET_ACCESS_KEY=should-never-leak" || kv == "GITHUB_TOKEN=ghp_secret_leak" {
			t.Fatalf("unrelated host secret leaked into restic subprocess: %s", kv)
		}
	}
	if !foundRepo {
		t.Fatalf("expected RESTIC_REPOSITORY in sanitized env")
	}
}

func TestParseRcloneVersion_GoDebugLastWinsAndTLS13(t *testing.T) {
	// Arrange
	out := "rclone v1.73.0\n- go/version: go1.26.2\n"

	// Act
	_, _, pqReenabled := ParseRcloneVersion(out, "tlsmlkem=0,tlsmlkem=1")
	_, _, pqTLS13Off := ParseRcloneVersion(out, "tls13=0")
	_, _, pqSecpOff := ParseRcloneVersion(out, "tlssecpmlkem=0")

	// Assert
	if !pqReenabled {
		t.Fatalf("expected last-wins tlsmlkem=1 to keep PQ-TLS enabled")
	}
	if pqTLS13Off {
		t.Fatalf("expected tls13=0 to disable PQ-TLS")
	}
	if pqSecpOff {
		t.Fatalf("expected tlssecpmlkem=0 to disable PQ-TLS")
	}
}

func TestResticEngine_RejectsInjectedIDsAndNulPaths(t *testing.T) {
	// Arrange
	eng := NewResticEngine("restic")
	spec := port.RepoSpec{URI: "/tmp/repo"}
	passCmd := []string{"echo", "pw"}

	// Act
	_, errList := eng.ListFiles(context.Background(), spec, passCmd, "--password-command=evil")
	_, errDiff := eng.Diff(context.Background(), spec, passCmd, "abc12345", "-o")
	errRestore := eng.Restore(context.Background(), spec, domain.RestoreRequest{
		PasswordCmd: passCmd,
		SnapshotID:  "-r",
		TargetDir:   t.TempDir(),
	}, nil)
	_, errForget := eng.Forget(context.Background(), spec, domain.ForgetRequest{
		PasswordCmd: passCmd,
		Retention:   domain.RetentionConfig{GroupBy: "host,--evil"},
	})
	_, _, errNul := writeFilesList(t.TempDir(), []string{"/tmp/a\x00b"})

	// Assert
	if domain.ErrorCode(errList) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for bad ListFiles snapshotID, got %v", errList)
	}
	if domain.ErrorCode(errDiff) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for bad Diff toID, got %v", errDiff)
	}
	if domain.ErrorCode(errRestore) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for bad Restore snapshotID, got %v", errRestore)
	}
	if domain.ErrorCode(errForget) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for bad Forget group_by, got %v", errForget)
	}
	if errNul == nil {
		t.Fatalf("expected error for NUL byte in file list")
	}
}

func TestShellQuoteJoinForOS(t *testing.T) {
	// Arrange
	parts := []string{`C:\Program Files\Kura\kura.exe`, "password-helper", "--key", "kura:profile:work:local"}

	// Act
	win := shellQuoteJoinForOS(parts, "windows")
	unix := shellQuoteJoinForOS([]string{"/opt/kura app/kura", "it's"}, "linux")

	// Assert
	if win != `"C:\Program Files\Kura\kura.exe" password-helper --key kura:profile:work:local` {
		t.Fatalf("unexpected windows quoting: %s", win)
	}
	if unix != `'/opt/kura app/kura' 'it'\''s'` {
		t.Fatalf("unexpected unix quoting: %s", unix)
	}
}

func TestWriteGDriveRemote_ValidatesRemoteNameAndJSON(t *testing.T) {
	// Arrange
	cfgPath := filepath.Join(t.TempDir(), "rclone.conf")

	// Act
	errBadRemote := WriteGDriveRemote(cfgPath, "bad:remote", `{"access_token":"tok"}`, "", "")
	errBadJSON := WriteGDriveRemote(cfgPath, "kura-gdrive", `{invalid`, "", "")

	// Assert
	if errBadRemote == nil {
		t.Fatalf("expected error for invalid remote name")
	}
	if errBadJSON == nil {
		t.Fatalf("expected error for invalid token JSON")
	}
}

func TestResticEngine_AllowsDirectResticPasswordWithoutPasswordCmd(t *testing.T) {
	// Arrange
	eng := NewResticEngine("restic")
	spec := port.RepoSpec{
		URI: "/tmp/repo",
		Env: map[string]string{"RESTIC_PASSWORD": "direct-init-password"},
	}

	// Act
	args, err := eng.commandArgs(spec, nil, "init", "--json")

	// Assert
	if err != nil {
		t.Fatalf("expected direct RESTIC_PASSWORD to succeed without passwordCmd, got %v", err)
	}
	for _, a := range args {
		if a == "--password-command=" {
			t.Fatalf("unexpected empty --password-command flag: %v", args)
		}
	}
}
