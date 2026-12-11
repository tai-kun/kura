package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func TestRcloneMirrorStatsTracker_MixedAddModifyDeleteUnmodified(t *testing.T) {
	// Arrange
	var tracker rcloneMirrorStatsTracker
	lines := []string{
		`{"level":"info","msg":"Copied (new)","object":"data/aa/pack1"}`,
		`{"level":"info","msg":"Copied (replaced existing)","object":"config"}`,
		`{"level":"info","msg":"Deleted","object":"snapshots/old"}`,
		`{"level":"warning","msg":"stats","stats":{"bytes":4096,"totalBytes":4096,"speed":2048,"transfers":2,"checks":5,"deletes":1}}`,
	}

	// Act
	var progressEvents []domain.Progress
	for _, line := range lines {
		if p, ok := tracker.consumeLine([]byte(line)); ok {
			progressEvents = append(progressEvents, p)
		}
	}
	res := tracker.summarize("ok")

	// Assert
	if len(progressEvents) != 1 || progressEvents[0].Percent != 100 || progressEvents[0].BytesDone != 4096 {
		t.Fatalf("unexpected progress events: %+v", progressEvents)
	}
	if res.FilesNew != 1 || res.FilesChanged != 2 || res.FilesDeleted != 1 || res.FilesUnmodified != 3 {
		t.Fatalf("unexpected file breakdown: %+v", res)
	}
	if res.FilesTransferred != 2 || res.BytesTransferred != 4096 || res.TotalBytes != 4096 {
		t.Fatalf("unexpected transfer totals: %+v", res)
	}
}

func TestRcloneMirrorStatsTracker_ExcludesUpdatedDirsFromUnmodified(t *testing.T) {
	// Arrange
	var tracker rcloneMirrorStatsTracker
	lines := []string{
		`{"level":"info","msg":"Copied (new)","object":"config"}`,
		`{"level":"info","msg":"Copied (new)","object":"data/a.pack"}`,
		`{"level":"info","msg":"Set directory modification time (using DirSetModTime)","object":"data"}`,
		`{"level":"notice","msg":"stats","stats":{"bytes":25,"totalBytes":25,"speed":0,"transfers":2,"checks":1,"deletes":0,"updatedDirs":1}}`,
	}

	// Act
	for _, line := range lines {
		tracker.consumeLine([]byte(line))
	}
	res := tracker.summarize("")

	// Assert
	if res.FilesNew != 2 || res.FilesChanged != 0 || res.FilesDeleted != 0 || res.FilesUnmodified != 0 {
		t.Fatalf("unexpected file breakdown with updatedDirs: %+v", res)
	}
}

func TestRcloneMirrorStatsTracker_FallbackWhenInfoEventsAbsent(t *testing.T) {
	// Arrange
	var tracker rcloneMirrorStatsTracker

	// Act
	tracker.consumeLine([]byte(`{"level":"warning","msg":"stats","stats":{"bytes":1024,"totalBytes":2048,"speed":512,"transfers":3,"checks":4,"deletes":1}}`))
	res := tracker.summarize("")

	// Assert
	if res.FilesNew != 3 || res.FilesChanged != 1 || res.FilesDeleted != 1 || res.FilesUnmodified != 3 {
		t.Fatalf("unexpected fallback file breakdown: %+v", res)
	}
	if res.FilesTransferred != 3 || res.BytesTransferred != 1024 || res.TotalBytes != 2048 {
		t.Fatalf("unexpected fallback byte totals: %+v", res)
	}
}

func TestRcloneMirror_RealSyncAndPullReportsStats(t *testing.T) {
	rcloneBin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone binary not available in PATH")
	}

	// Arrange
	dir := t.TempDir()
	localRepo := filepath.Join(dir, "local-repo")
	remoteRoot := filepath.Join(dir, "remote-root")
	pullDir := filepath.Join(dir, "pulled-repo")
	if err := os.MkdirAll(localRepo, 0o750); err != nil {
		t.Fatalf("mkdir localRepo: %v", err)
	}
	if err := os.MkdirAll(remoteRoot, 0o750); err != nil {
		t.Fatalf("mkdir remoteRoot: %v", err)
	}
	rcloneCfg := filepath.Join(dir, "rclone.conf")
	if err := os.WriteFile(rcloneCfg, []byte("[testremote]\ntype = alias\nremote = "+remoteRoot+"\n"), 0o600); err != nil {
		t.Fatalf("write rclone.conf: %v", err)
	}

	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(localRepo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	writeFile("config", "restic-config-v1")
	writeFile("data/a.pack", "payload-a")
	writeFile("data/b.pack", "payload-b")
	writeFile("data/old.pack", "payload-old")

	mirror := NewRcloneMirror(rcloneBin)
	remoteSpec := port.RepoSpec{
		URI: "rclone:testremote:mirror",
		Env: map[string]string{
			"RCLONE_CONFIG":  rcloneCfg,
			"RCLONE_DISABLE": "copy",
		},
	}

	// Act 1: initial sync transfers all 4 new files and emits progress.
	var progressCount int
	res1, err := mirror.SyncToRemote(context.Background(), port.MirrorSyncRequest{
		LocalRepoPath: localRepo,
		RemoteSpec:    remoteSpec,
	}, func(domain.Progress) {
		progressCount++
	})

	// Assert 1
	if err != nil {
		t.Fatalf("initial SyncToRemote failed: %v (detail=%s)", err, res1.DetailLog)
	}
	if progressCount == 0 {
		t.Fatalf("expected at least one progress event during SyncToRemote")
	}
	if res1.FilesNew != 4 || res1.FilesChanged != 0 || res1.FilesUnmodified != 0 || res1.BytesTransferred <= 0 || res1.TotalBytes <= 0 {
		t.Fatalf("unexpected initial sync stats: %+v", res1)
	}

	// Arrange 2: 2 unchanged, 1 modified (longer + newer mtime), 1 new, 1 deleted.
	future := time.Now().Add(2 * time.Second)
	writeFile("data/b.pack", "payload-b-updated-longer")
	if err := os.Chtimes(filepath.Join(localRepo, "data/b.pack"), future, future); err != nil {
		t.Fatalf("chtimes b.pack: %v", err)
	}
	writeFile("data/c.pack", "payload-c-new")
	if err := os.Remove(filepath.Join(localRepo, "data/old.pack")); err != nil {
		t.Fatalf("remove old.pack: %v", err)
	}

	// Act 2: incremental sync with add + modify + delete + unchanged.
	res2, err := mirror.SyncToRemote(context.Background(), port.MirrorSyncRequest{
		LocalRepoPath: localRepo,
		RemoteSpec:    remoteSpec,
	}, nil)

	// Assert 2
	if err != nil {
		t.Fatalf("incremental SyncToRemote failed: %v (detail=%s)", err, res2.DetailLog)
	}
	if res2.FilesNew != 1 || res2.FilesChanged != 2 || res2.FilesDeleted != 1 || res2.FilesUnmodified != 2 {
		t.Fatalf("unexpected incremental sync stats: %+v (detail=%s)", res2, res2.DetailLog)
	}
	if res2.BytesTransferred <= 0 || res2.TotalBytes <= 0 {
		t.Fatalf("expected positive transferred bytes on incremental sync: %+v", res2)
	}

	// Act 3: pull from remote reports transferred files and bytes.
	pullRes, err := mirror.PullFromRemote(context.Background(), port.MirrorPullRequest{
		RemoteSpec:    remoteSpec,
		LocalRepoPath: pullDir,
	}, nil)

	// Assert 3
	if err != nil {
		t.Fatalf("PullFromRemote failed: %v (detail=%s)", err, pullRes.DetailLog)
	}
	if pullRes.FilesNew != 4 || pullRes.BytesTransferred <= 0 || pullRes.TotalBytes <= 0 {
		t.Fatalf("unexpected pull stats: %+v", pullRes)
	}
	for name, detail := range map[string]string{
		"sync1": res1.DetailLog,
		"sync2": res2.DetailLog,
		"pull":  pullRes.DetailLog,
	} {
		if detail == "" || !domain.IsValidJSONL(detail) {
			t.Fatalf("expected %s DetailLog to be non-empty valid JSONL, got: %q", name, detail)
		}
	}
}
