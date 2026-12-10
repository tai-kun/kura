package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
)

func TestTOMLConfigStore_RoundTrip(t *testing.T) {
	// Arrange
	cfgPath := filepath.Join(t.TempDir(), "kura", "config.toml")
	st := NewTOMLConfigStore(cfgPath, "0.1.0")
	ctx := context.Background()

	// Act
	initial, err := st.Load(ctx)
	if err != nil {
		t.Fatalf("Load default failed: %v", err)
	}
	initial.Profiles = append(initial.Profiles, config.NewLocalFirstProfile(
		"work-main", "Work", []string{"/home/user/projects"}, "/mnt/backup/repo", "/mnt/backup", ".kura-target",
	))
	if err := st.Save(ctx, initial); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	loaded, err := st.Load(ctx)

	// Assert
	if err != nil {
		t.Fatalf("Load saved failed: %v", err)
	}
	if len(loaded.Profiles) != 1 || loaded.Profiles[0].ID != "work-main" {
		t.Fatalf("unexpected profiles: %+v", loaded.Profiles)
	}
}

func TestSQLiteHistoryStore_ConcurrentWALReadWrite(t *testing.T) {
	// Arrange
	dbPath := filepath.Join(t.TempDir(), "history.db")
	ctx := context.Background()
	writer, err := NewSQLiteHistoryStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	defer func() { _ = writer.Close() }()

	reader, err := NewSQLiteHistoryStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("open reader: %v", err)
	}
	defer func() { _ = reader.Close() }()

	// Act
	var wg sync.WaitGroup
	errCh := make(chan error, 40)
	for i := range 20 {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			now := time.Now().UTC()
			rec := domain.RunRecord{
				ID:            fmt.Sprintf("run-%02d", idx),
				ProfileID:     "work",
				TargetID:      "local",
				Operation:     domain.RunOpBackup,
				TriggerSource: domain.TriggerSchedule,
				Status:        domain.RunStatusSuccess,
				StartedAt:     now,
				FinishedAt:    &now,
				BytesAdded:    int64(idx * 1024),
			}
			if err := writer.RecordRun(ctx, rec); err != nil {
				errCh <- err
			}
		}(i)
		go func() {
			defer wg.Done()
			if _, err := reader.QueryRuns(ctx, domain.RunFilter{ProfileID: "work", Limit: 10}); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)

	// Assert
	for err := range errCh {
		t.Fatalf("concurrent WAL operation failed: %v", err)
	}

	runs, err := reader.QueryRuns(ctx, domain.RunFilter{ProfileID: "work", Limit: 50})
	if err != nil {
		t.Fatalf("QueryRuns failed: %v", err)
	}
	if len(runs) != 20 {
		t.Fatalf("expected 20 runs, got %d", len(runs))
	}

	if err := writer.SetCursor(ctx, "check_subset:work:local", "3/10"); err != nil {
		t.Fatalf("SetCursor failed: %v", err)
	}
	cursor, err := reader.GetCursor(ctx, "check_subset:work:local")
	if err != nil || cursor != "3/10" {
		t.Fatalf("expected cursor 3/10, got %q (err=%v)", cursor, err)
	}

	cacheRec := domain.UpdateCacheRecord{
		LatestVersion: "v1.0.0",
		ReleaseURL:    "https://example.com/release",
		ReleaseNotes:  "notes",
		Assets:        []domain.ReleaseAsset{{Name: "kura.deb", DownloadURL: "https://example.com/kura.deb", Size: 1024}},
		CheckedAt:     time.Now().UTC(),
	}
	if err := writer.SetUpdateCache(ctx, cacheRec); err != nil {
		t.Fatalf("SetUpdateCache failed: %v", err)
	}
	gotCache, err := reader.GetUpdateCache(ctx)
	if err != nil || gotCache == nil || gotCache.LatestVersion != "v1.0.0" {
		t.Fatalf("unexpected update cache: %+v (err=%v)", gotCache, err)
	}
}

func TestSQLiteHistoryStore_LinearizableAdvanceCursor(t *testing.T) {
	// Arrange
	dbPath := filepath.Join(t.TempDir(), "linear.db")
	ctx := context.Background()
	st, err := NewSQLiteHistoryStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Act
	var wg sync.WaitGroup
	errCh := make(chan error, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.AdvanceCursor(ctx, "counter", func(prev string) string {
				n := 0
				_, _ = fmt.Sscanf(prev, "%d", &n)
				return fmt.Sprintf("%d", n+1)
			})
			if err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)

	// Assert
	for err := range errCh {
		t.Fatalf("AdvanceCursor failed: %v", err)
	}
	finalVal, err := st.GetCursor(ctx, "counter")
	if err != nil || finalVal != "10" {
		t.Fatalf("expected linearizable final counter 10, got %q (err=%v)", finalVal, err)
	}
}

func TestTOMLConfigStore_RejectsDeepNestingAndOversizedProfile(t *testing.T) {
	// Arrange
	deep := make([]byte, 0, 100)
	for range 40 {
		deep = append(deep, '[')
	}
	for range 40 {
		deep = append(deep, ']')
	}
	oversized := make([]byte, MaxProfileTOMLBytes+1)

	// Act
	_, errDeep := UnmarshalProfileTOML(deep)
	_, errSize := UnmarshalProfileTOML(oversized)

	// Assert
	if domain.ErrorCode(errDeep) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for deep TOML nesting, got %v", errDeep)
	}
	if domain.ErrorCode(errSize) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for oversized TOML, got %v", errSize)
	}
}

func TestSQLiteHistoryStore_SpecialCharsPathAndInvariants(t *testing.T) {
	// Arrange
	specialDir := "dir#1?test"
	if runtime.GOOS == "windows" {
		specialDir = "dir#1%20test"
	}
	dbPath := filepath.Join(t.TempDir(), specialDir, "history.db")
	st, err := NewSQLiteHistoryStore(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore with # and ? in path failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Act
	badRec := domain.RunRecord{
		ID:        "bad",
		StartedAt: time.Now().UTC(),
		FilesNew:  -1,
	}
	invErr := st.RecordRun(context.Background(), badRec)

	// Assert
	if domain.ErrorCode(invErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invariant violation error for negative counter, got %v", invErr)
	}
}

func TestTOMLConfigStore_MultilineStringDoesNotBypassNestingGuard(t *testing.T) {
	// Arrange
	nested := make([]byte, 0, 128)
	nested = append(nested, []byte("a = \"\"\"hello \" world\"\"\"\nb = ")...)
	for range 40 {
		nested = append(nested, '[')
	}
	for range 40 {
		nested = append(nested, ']')
	}

	// Act
	_, err := UnmarshalProfileTOML(nested)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected nesting guard to reject deep array after multiline string with quote, got %v", err)
	}
}

func TestTOMLConfigStore_CacheIsolationAndInvalidation(t *testing.T) {
	// Arrange
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	st := NewTOMLConfigStore(cfgPath, "1.0.0")
	st.SetStatTTL(0)
	ctx := context.Background()
	initial := config.DefaultAppConfig("1.0.0")
	initial.Profiles = append(initial.Profiles, config.NewLocalFirstProfile(
		"p1", "Work", []string{"/data/a"}, "/mnt/repo", "/mnt/backup", ".kura-target",
	))
	if err := st.Save(ctx, initial); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// Act
	first, err := st.Load(ctx)
	if err != nil {
		t.Fatalf("first Load failed: %v", err)
	}
	first.Profiles[0].Name = "MUTATED"
	first.Profiles[0].Targets[0].Selection.Paths[0] = "/mutated"
	first.Profiles[0].Targets[0].Options["injected"] = "bad"

	second, err := st.Load(ctx)
	if err != nil {
		t.Fatalf("second Load failed: %v", err)
	}

	// Assert
	if second.Profiles[0].Name != "Work" || second.Profiles[0].Targets[0].Selection.Paths[0] != "/data/a" {
		t.Fatalf("caller mutation leaked into cache: %+v", second.Profiles[0])
	}
	if _, exists := second.Profiles[0].Targets[0].Options["injected"]; exists {
		t.Fatalf("caller map mutation leaked into cache")
	}

	// Act
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config.toml: %v", err)
	}
	updated := strings.Replace(string(raw), "Work", "ExternalEdit", 1)
	if err := os.WriteFile(cfgPath, []byte(updated), 0o600); err != nil {
		t.Fatalf("write external edit: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(cfgPath, future, future)

	third, err := st.Load(ctx)
	if err != nil {
		t.Fatalf("third Load failed: %v", err)
	}

	// Assert
	if third.Profiles[0].Name != "ExternalEdit" {
		t.Fatalf("expected cache invalidation after external edit, got %q", third.Profiles[0].Name)
	}

	// Act
	snap, err := st.LoadSnapshot(ctx)
	if err != nil {
		t.Fatalf("LoadSnapshot failed: %v", err)
	}

	// Assert
	if snap.Profiles[0].Name != "ExternalEdit" {
		t.Fatalf("expected snapshot name ExternalEdit, got %q", snap.Profiles[0].Name)
	}
}

func TestSQLiteHistoryStore_DeleteRuns(t *testing.T) {
	// Arrange
	ctx := context.Background()
	st, err := NewSQLiteHistoryStore(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	for i := range 5 {
		fin := base.Add(time.Duration(i+1) * time.Minute)
		rec := domain.RunRecord{
			ID:            fmt.Sprintf("run-%d", i),
			ProfileID:     "work",
			TargetID:      "local",
			Operation:     domain.RunOpBackup,
			TriggerSource: domain.TriggerManual,
			Status:        domain.RunStatusSuccess,
			StartedAt:     base.Add(time.Duration(i) * time.Minute),
			FinishedAt:    &fin,
		}
		if err := st.RecordRun(ctx, rec); err != nil {
			t.Fatalf("RecordRun(%d): %v", i, err)
		}
	}

	// Arrange: warm the query cache before deletion
	before, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil || len(before) != 5 {
		t.Fatalf("QueryRuns before delete: len=%d err=%v", len(before), err)
	}

	// Act: empty slice & whitespace-only IDs
	emptyCount, err := st.DeleteRuns(ctx, nil)
	if err != nil || emptyCount != 0 {
		t.Fatalf("DeleteRuns(nil) = (%d, %v), want (0, nil)", emptyCount, err)
	}
	blankCount, err := st.DeleteRuns(ctx, []string{"", "   "})
	if err != nil || blankCount != 0 {
		t.Fatalf("DeleteRuns(blank) = (%d, %v), want (0, nil)", blankCount, err)
	}

	// Act: delete multiple with duplicates, whitespace, and non-existent IDs
	deleted, err := st.DeleteRuns(ctx, []string{"run-1", "run-3", "run-1", "  ", "does-not-exist", " run-3 "})
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteRuns(mixed) = (%d, %v), want (2, nil)", deleted, err)
	}

	// Assert: cache invalidated and remaining records are exact
	after, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil || len(after) != 3 {
		t.Fatalf("QueryRuns after delete: len=%d err=%v", len(after), err)
	}
	for _, r := range after {
		if r.ID == "run-1" || r.ID == "run-3" {
			t.Fatalf("expected deleted run %s to be absent from cached query", r.ID)
		}
	}

	// Arrange: large batch exceeding maxDeleteRunsChunkSize (250) to verify chunked transaction deletion
	const totalBulk = 560
	const deleteBulk = 520
	bulkIDs := make([]string, 0, deleteBulk)
	for i := range totalBulk {
		id := fmt.Sprintf("bulk-%04d", i)
		fin := base.Add(time.Duration(i+10) * time.Second)
		if err := st.RecordRun(ctx, domain.RunRecord{
			ID:            id,
			ProfileID:     "bulk",
			TargetID:      "local",
			Operation:     domain.RunOpBackup,
			TriggerSource: domain.TriggerManual,
			Status:        domain.RunStatusSuccess,
			StartedAt:     base.Add(time.Duration(i) * time.Second),
			FinishedAt:    &fin,
		}); err != nil {
			t.Fatalf("RecordRun(bulk %d): %v", i, err)
		}
		if i < deleteBulk {
			bulkIDs = append(bulkIDs, id)
		}
	}

	// Act
	bulkDeleted, err := st.DeleteRuns(ctx, bulkIDs)

	// Assert
	if err != nil || bulkDeleted != deleteBulk {
		t.Fatalf("DeleteRuns(bulk %d) = (%d, %v), want (%d, nil)", deleteBulk, bulkDeleted, err, deleteBulk)
	}
	bulkRemaining, err := st.QueryRuns(ctx, domain.RunFilter{ProfileID: "bulk", Limit: 100})
	if err != nil || len(bulkRemaining) != totalBulk-deleteBulk {
		t.Fatalf("expected %d remaining bulk runs, got %d (err=%v)", totalBulk-deleteBulk, len(bulkRemaining), err)
	}
}

func TestSQLiteHistoryStore_MarkRunInterruptedIfRunningIsAtomic(t *testing.T) {
	ctx := context.Background()
	s, err := NewSQLiteHistoryStore(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	defer func() { _ = s.Close() }()

	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	runningRec := domain.RunRecord{
		ID:            "run-atomic-1",
		ProfileID:     "work",
		TargetID:      "local",
		Operation:     domain.RunOpBackup,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusRunning,
		StartedAt:     now,
	}
	if err := s.RecordRun(ctx, runningRec); err != nil {
		t.Fatalf("RecordRun running: %v", err)
	}

	// Simulate concurrent completion before reconciliation writes.
	doneAt := now.Add(5 * time.Second)
	completedRec := runningRec
	completedRec.Status = domain.RunStatusSuccess
	completedRec.FinishedAt = &doneAt
	completedRec.SnapshotID = "snap-ok"
	if err := s.RecordRun(ctx, completedRec); err != nil {
		t.Fatalf("RecordRun completed: %v", err)
	}

	reconcileRec := runningRec
	reconcileRec.Status = domain.RunStatusFailed
	reconcileRec.FinishedAt = &doneAt
	reconcileRec.ErrorCode = domain.ErrCodeBackupInterrupted
	reconcileRec.DetailLog = "interrupted: test"

	updated, err := s.MarkRunInterruptedIfRunning(ctx, reconcileRec)
	if err != nil {
		t.Fatalf("MarkRunInterruptedIfRunning on completed: %v", err)
	}
	if updated {
		t.Fatalf("expected atomic CAS not to overwrite completed run")
	}

	runs, err := s.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil || len(runs) != 1 {
		t.Fatalf("QueryRuns: len=%d err=%v", len(runs), err)
	}
	if runs[0].Status != domain.RunStatusSuccess || runs[0].SnapshotID != "snap-ok" {
		t.Fatalf("expected completed run preserved, got %+v", runs[0])
	}

	// Now verify a genuinely still-running record IS transitioned.
	orphanRec := runningRec
	orphanRec.ID = "run-atomic-orphan"
	if err := s.RecordRun(ctx, orphanRec); err != nil {
		t.Fatalf("RecordRun orphan: %v", err)
	}
	orphanReconcile := orphanRec
	orphanReconcile.Status = domain.RunStatusFailed
	orphanReconcile.FinishedAt = &doneAt
	orphanReconcile.ErrorCode = domain.ErrCodeBackupInterrupted
	orphanReconcile.DetailLog = "interrupted: test"
	updated, err = s.MarkRunInterruptedIfRunning(ctx, orphanReconcile)
	if err != nil || !updated {
		t.Fatalf("expected orphan running record transitioned, updated=%v err=%v", updated, err)
	}
}
