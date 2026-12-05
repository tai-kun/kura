package store

import (
	"context"
	"fmt"
	"path/filepath"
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
	defer writer.Close()

	reader, err := NewSQLiteHistoryStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("open reader: %v", err)
	}
	defer reader.Close()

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
	defer st.Close()

	// Act: 10 concurrent increments via BEGIN IMMEDIATE must never lose an update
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
