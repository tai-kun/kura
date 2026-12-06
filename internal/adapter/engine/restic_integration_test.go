//declscope:namespace restic

package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func buildTestPasswordHelper(t *testing.T, dir, password string) string {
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
	_, _ = fmt.Fprint(os.Stdout, ` + strconv.Quote(password) + `)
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
		t.Fatalf("build test password helper: %v\n%s", err, out)
	}
	return binPath
}

func TestResticEngine_RealResticOperations(t *testing.T) {
	resticBin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic binary not found in PATH")
	}

	// Arrange
	dir := t.TempDir()
	repoDir := filepath.Join(dir, "repo")
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	fileA := filepath.Join(srcDir, "a.txt")
	fileB := filepath.Join(srcDir, "b.txt")
	if err := os.WriteFile(fileA, []byte("alpha v1\n"), 0o600); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}

	pwHelper := buildTestPasswordHelper(t, dir, "multi\nline\npassphrase-2026")

	eng := NewResticEngine(resticBin)
	eng.SetRuntimeDir(filepath.Join(dir, "runtime"))
	spec := port.RepoSpec{URI: repoDir}
	passCmd := []string{pwHelper}
	ctx := context.Background()

	// Act 1: Init + 2 backups
	if err := eng.Init(ctx, spec, passCmd); err != nil {
		t.Fatalf("real restic init: %v", err)
	}
	bk1, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{fileA},
		Tags:        []string{"profile:integ"},
	}, nil)
	if err != nil || bk1.SnapshotID == "" {
		t.Fatalf("real restic backup 1: res=%+v err=%v", bk1, err)
	}

	if err := os.WriteFile(fileA, []byte("alpha v2 modified\n"), 0o600); err != nil {
		t.Fatalf("update a.txt: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("beta added\n"), 0o600); err != nil {
		t.Fatalf("write b.txt: %v", err)
	}
	bk2, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{fileA, fileB},
		Tags:        []string{"profile:integ"},
	}, nil)
	if err != nil || bk2.SnapshotID == "" || bk2.SnapshotID == bk1.SnapshotID {
		t.Fatalf("real restic backup 2: res=%+v err=%v", bk2, err)
	}

	// Act 2: ListFiles + Diff
	entries, err := eng.ListFiles(ctx, spec, passCmd, bk2.SnapshotID)
	if err != nil {
		t.Fatalf("real restic ListFiles: %v", err)
	}
	foundA, foundB := false, false
	for _, e := range entries {
		norm := filepath.ToSlash(e.Path)
		if strings.HasSuffix(norm, "/a.txt") {
			foundA = true
		}
		if strings.HasSuffix(norm, "/b.txt") {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Fatalf("expected a.txt and b.txt in ListFiles, got %+v", entries)
	}

	diffs, err := eng.Diff(ctx, spec, passCmd, bk1.SnapshotID, bk2.SnapshotID)
	if err != nil {
		t.Fatalf("real restic Diff: %v", err)
	}
	if len(diffs) == 0 {
		t.Fatalf("expected non-empty diff between snap1 and snap2")
	}

	// Act 3: Forget with MinKeepGuard (must block deletion) then Forget allowing deletion + Prune
	guarded, err := eng.Forget(ctx, spec, domain.ForgetRequest{
		PasswordCmd: passCmd,
		Tags:        []string{"profile:integ"},
		Retention:   domain.RetentionConfig{GroupBy: "tags", KeepLast: 1, MinKeepGuard: 2},
	})
	if err != nil {
		t.Fatalf("real restic Forget (guarded): %v", err)
	}
	if !guarded.GuardTriggered {
		t.Fatalf("expected MinKeepGuard to trigger, got %+v", guarded)
	}

	forgotten, err := eng.Forget(ctx, spec, domain.ForgetRequest{
		PasswordCmd: passCmd,
		Tags:        []string{"profile:integ"},
		Retention:   domain.RetentionConfig{GroupBy: "tags", KeepLast: 1, MinKeepGuard: 1},
	})
	if err != nil {
		t.Fatalf("real restic Forget: %v", err)
	}
	if forgotten.GuardTriggered {
		t.Fatalf("did not expect guard triggered: %+v", forgotten)
	}
	if err := eng.Prune(ctx, spec, passCmd); err != nil {
		t.Fatalf("real restic Prune: %v", err)
	}
	snapsAfter, err := eng.Snapshots(ctx, spec, passCmd, []string{"profile:integ"})
	if err != nil || len(snapsAfter) != 1 {
		t.Fatalf("expected 1 snapshot after Forget+Prune, got len=%d err=%v", len(snapsAfter), err)
	}

	// Act 4: ListLocks + Unlock on clean repo
	if err := eng.Unlock(ctx, spec, passCmd); err != nil {
		t.Fatalf("real restic Unlock: %v", err)
	}
	locks, err := eng.ListLocks(ctx, spec, passCmd)
	if err != nil || len(locks) != 0 {
		t.Fatalf("expected 0 locks after Unlock, got locks=%+v err=%v", locks, err)
	}
}
