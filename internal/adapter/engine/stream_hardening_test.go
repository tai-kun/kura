package engine

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func TestReadBoundedLines_CapsOversizedLineAndContinues(t *testing.T) {
	// Arrange
	oversized := strings.Repeat("x", maxStreamLineBytes+128*1024)
	input := oversized + "\nsecond-line\n"
	var got []string

	// Act
	err := readBoundedLines(strings.NewReader(input), func(line []byte) {
		got = append(got, string(line))
	})

	// Assert
	if err != nil {
		t.Fatalf("readBoundedLines error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(got))
	}
	if len(got[0]) != maxStreamLineBytes {
		t.Fatalf("expected first line capped to %d bytes, got %d", maxStreamLineBytes, len(got[0]))
	}
	if strings.TrimSpace(got[1]) != "second-line" {
		t.Fatalf("expected second line preserved, got %q", got[1])
	}
}

func TestResticEngine_BackupStreamsLargeStdoutAndStderrWithoutDeadlockOrSplitJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake binary test runs on Unix")
	}

	// Arrange
	dir := t.TempDir()
	fakeRestic := filepath.Join(dir, "fake-restic.sh")
	script := `#!/bin/sh
python3 - << 'PY'
import sys, json
# Emit an oversized (>1.5 MiB) stdout line followed by valid summary JSON.
sys.stdout.write("X" * (1600 * 1024) + "\n")
sys.stdout.write(json.dumps({
    "message_type": "summary",
    "snapshot_id": "abcdef1234567890",
    "files_new": 2,
    "files_changed": 0,
    "files_unmodified": 0,
    "data_added": 100,
    "total_bytes_processed": 100
}) + "\n")
sys.stdout.flush()

# Emit >300 KiB of stderr NDJSON error lines (exceeding 256 KiB headTailBuffer).
for i in range(2500):
    sys.stderr.write(json.dumps({
        "message_type": "error",
        "error": {"message": f"permission denied on file {i:04d} " + ("a" * 80)},
        "item": f"/data/file_{i:04d}"
    }) + "\n")
sys.stderr.flush()
PY
`
	if err := os.WriteFile(fakeRestic, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake restic: %v", err)
	}

	eng := NewResticEngine(fakeRestic)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Act
	res, err := eng.Backup(ctx, port.RepoSpec{
		URI: filepath.Join(dir, "repo"),
		Env: map[string]string{"RESTIC_PASSWORD": "dummy-password-123"},
	}, domain.BackupRequest{
		Files: []string{filepath.Join(dir, "a.txt")},
	}, nil)

	// Assert
	if err != nil {
		t.Fatalf("Backup failed: %v", err)
	}
	if res.SnapshotID != "abcdef1234567890" {
		t.Fatalf("expected snapshot ID abcdef1234567890, got %q", res.SnapshotID)
	}
	if res.SkippedCount != 2500 {
		t.Fatalf("expected SkippedCount=2500, got %d", res.SkippedCount)
	}
	if len(res.DetailLog) > detailLogHeadBytes+detailLogTailBytes {
		t.Fatalf("DetailLog exceeded budget: %d > %d", len(res.DetailLog), detailLogHeadBytes+detailLogTailBytes)
	}
	if !domain.IsUnifiedJSONL(res.DetailLog) {
		t.Fatalf("expected DetailLog to be valid unified JSONL")
	}
	if strings.Contains(res.DetailLog, "... [truncated") {
		t.Fatalf("unexpected plain-text headTailBuffer truncation marker in DetailLog")
	}
	if count := strings.Count(res.DetailLog, `"event":"log_truncated"`); count != 1 {
		t.Fatalf("expected exactly 1 log_truncated marker, got %d", count)
	}
}

func TestResticEngine_CheckStreamsLargeOutputAndPreservesErrorClassification(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake binary test runs on Unix")
	}

	// Arrange
	dir := t.TempDir()
	fakeRestic := filepath.Join(dir, "fake-restic-check.sh")
	script := `#!/bin/sh
python3 - << 'PY'
import sys
for i in range(2500):
    sys.stdout.write(f"checking pack {i:04d} " + ("b" * 100) + "\n")
sys.stdout.flush()
sys.stderr.write("repository is already locked by PID 9999\n")
sys.stderr.flush()
sys.exit(11)
PY
`
	if err := os.WriteFile(fakeRestic, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake restic check: %v", err)
	}

	eng := NewResticEngine(fakeRestic)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Act
	res, err := eng.Check(ctx, port.RepoSpec{
		URI: filepath.Join(dir, "repo"),
		Env: map[string]string{"RESTIC_PASSWORD": "dummy-password-123"},
	}, domain.CheckRequest{})

	// Assert
	if err == nil {
		t.Fatalf("expected error from failing check")
	}
	if domain.ErrorCode(err) != domain.ErrCodeEngineRepoLocked {
		t.Fatalf("expected ErrCodeEngineRepoLocked, got %q (%v)", domain.ErrorCode(err), err)
	}
	if res.Passed {
		t.Fatalf("expected Passed=false")
	}
	if len(res.DetailLog) > detailLogHeadBytes+detailLogTailBytes {
		t.Fatalf("DetailLog exceeded budget: %d > %d", len(res.DetailLog), detailLogHeadBytes+detailLogTailBytes)
	}
	if !domain.IsUnifiedJSONL(res.DetailLog) {
		t.Fatalf("expected DetailLog to be valid unified JSONL")
	}
	if strings.Contains(res.DetailLog, "... [truncated") {
		t.Fatalf("unexpected plain-text truncation marker in Check DetailLog")
	}
}

func TestResticEngine_BackupExitCode3PopulatesDetailLogWhenEmpty(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake binary test runs on Unix")
	}

	// Arrange
	dir := t.TempDir()
	fakeRestic := filepath.Join(dir, "fake-restic-exit3.sh")
	script := `#!/bin/sh
python3 - << 'PY'
import sys, json
sys.stdout.write(json.dumps({
    "message_type": "summary",
    "snapshot_id": "partialsnap123",
    "files_new": 1,
    "files_changed": 0,
    "files_unmodified": 0,
    "data_added": 64,
    "total_bytes_processed": 64
}) + "\n")
sys.stdout.flush()
sys.exit(3)
PY
`
	if err := os.WriteFile(fakeRestic, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake restic exit3: %v", err)
	}

	eng := NewResticEngine(fakeRestic)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Act
	res, err := eng.Backup(ctx, port.RepoSpec{
		URI: filepath.Join(dir, "repo"),
		Env: map[string]string{"RESTIC_PASSWORD": "dummy-password-123"},
	}, domain.BackupRequest{
		Files: []string{filepath.Join(dir, "a.txt")},
	}, nil)

	// Assert
	if err != nil {
		t.Fatalf("expected exit code 3 with snapshot to succeed with warning, got err=%v", err)
	}
	if res.SnapshotID != "partialsnap123" || res.SkippedCount != 1 {
		t.Fatalf("expected snapshot=partialsnap123 and SkippedCount=1, got %+v", res)
	}
	if !domain.IsUnifiedJSONL(res.DetailLog) {
		t.Fatalf("expected valid unified JSONL DetailLog, got %q", res.DetailLog)
	}
	if !strings.Contains(res.DetailLog, `"event":"partial_backup"`) {
		t.Fatalf("expected partial_backup event in DetailLog, got %q", res.DetailLog)
	}
}
