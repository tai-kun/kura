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
