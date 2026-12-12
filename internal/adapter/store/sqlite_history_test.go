//declscope:namespace sqliteHistory

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestBuildSQLiteDSN_PropertyBasedWindowsDriveLetterNoAuthority(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(29, 2026))
	drives := []string{"C", "D", "E", "Z", "c", "f"}
	segments := []string{
		"Users", "alice", "AppData", "Local", "Kura Backup",
		"dir#1", "query?test", "100%data", "日本語フォルダ", "sub.dir",
	}
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	var checked int

	// Act & Assert
	for range 250 {
		drive := drives[rng.IntN(len(drives))]
		depth := 1 + rng.IntN(4)
		parts := make([]string, 0, depth+2)
		parts = append(parts, drive+":")
		for range depth {
			parts = append(parts, segments[rng.IntN(len(segments))])
		}
		parts = append(parts, "history.db")
		slashPath := strings.Join(parts, "/")

		dsn := formatSQLiteFileURI(slashPath, q)
		parsed, err := url.Parse(dsn)
		if err != nil {
			t.Fatalf("url.Parse(%q) failed: %v", dsn, err)
		}
		checked++

		if parsed.Scheme != "file" {
			t.Fatalf("expected scheme file, got %q for %q", parsed.Scheme, dsn)
		}
		if parsed.Host != "" {
			t.Fatalf("drive letter misinterpreted as URI authority host=%q in %q", parsed.Host, dsn)
		}
		if !strings.HasPrefix(dsn, "file:///") {
			t.Fatalf("expected triple-slash file:/// URI, got %q", dsn)
		}
		if parsed.Path != "/"+slashPath {
			t.Fatalf("decoded path = %q, want %q (dsn=%q)", parsed.Path, "/"+slashPath, dsn)
		}
		if parsed.Fragment != "" {
			t.Fatalf("hash in path leaked into URL fragment %q (dsn=%q)", parsed.Fragment, dsn)
		}
	}

	if checked < 250 {
		t.Fatalf("expected >= 250 checked cases, got %d", checked)
	}
}

func TestSQLiteHistoryStore_TruncatesOversizedDetailLogAsValidJSONL(t *testing.T) {
	// Arrange
	ctx := context.Background()
	st, err := NewSQLiteHistoryStore(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	var lines []string
	for i := range 2500 {
		lines = append(lines, domain.FormatJSONLogEntry(domain.JSONLogEntry{
			Level:  domain.LogLevelInfo,
			Source: domain.LogSourceRestic,
			Event:  "check",
			Msg:    fmt.Sprintf("check entry %04d %s", i, strings.Repeat("データ", 20)),
		}))
	}
	now := time.Now().UTC()
	rec := domain.RunRecord{
		ID:            "run-large-jsonl",
		ProfileID:     "p1",
		TargetID:      "t1",
		Operation:     domain.RunOpCheck,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusSuccess,
		StartedAt:     now,
		FinishedAt:    &now,
		DetailLog:     strings.Join(lines, "\n"),
	}

	// Act
	if err := st.RecordRun(ctx, rec); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	got, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil {
		t.Fatalf("QueryRuns: %v", err)
	}

	// Assert
	if len(got) != 1 {
		t.Fatalf("expected 1 run, got %d", len(got))
	}
	detail := got[0].DetailLog
	if len(detail) > maxStoredDetailLogBytes {
		t.Fatalf("stored DetailLog exceeds limit: %d > %d", len(detail), maxStoredDetailLogBytes)
	}
	if !utf8.ValidString(detail) {
		t.Fatalf("stored DetailLog is not valid UTF-8")
	}
	if !domain.IsValidJSONL(detail) {
		t.Fatalf("stored DetailLog is not valid JSONL")
	}
	if !strings.Contains(detail, `"event":"log_truncated"`) {
		t.Fatalf("expected log_truncated marker in oversized DetailLog")
	}
}

func TestSQLiteHistoryStore_QueryRunsNormalizesLegacyPlainTextDetailLog(t *testing.T) {
	// Arrange
	ctx := context.Background()
	st, err := NewSQLiteHistoryStore(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	started := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	finished := started.Add(time.Minute)
	_, err = st.db.ExecContext(ctx, `
		INSERT INTO runs (
			id, profile_id, target_id, operation, trigger_source, status,
			started_at, finished_at, detail_log
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		"legacy-run-1", "p1", "t1", string(domain.RunOpBackup), string(domain.TriggerManual), string(domain.RunStatusFailed),
		started.Format(sortableTimestampLayout), finished.Format(sortableTimestampLayout),
		"plain error line 1\nsecond line token=legacySecret999",
	)
	if err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	// Act
	runs, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil {
		t.Fatalf("QueryRuns: %v", err)
	}

	// Assert
	if len(runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runs))
	}
	if !domain.IsValidJSONL(runs[0].DetailLog) {
		t.Fatalf("expected legacy DetailLog normalized to valid JSONL, got %q", runs[0].DetailLog)
	}
	if strings.Contains(runs[0].DetailLog, "legacySecret999") {
		t.Fatalf("expected secret in legacy DetailLog to be redacted, got %q", runs[0].DetailLog)
	}
	lines := strings.Split(runs[0].DetailLog, "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSONL lines, got %d", len(lines))
	}
	var entry domain.JSONLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("unmarshal normalized line: %v", err)
	}
	if entry.Source != domain.LogSourceLegacy || entry.Event != "raw_line" {
		t.Fatalf("unexpected legacy normalized entry: %+v", entry)
	}
}

func TestSQLiteHistoryStore_EnforcesUnifiedJSONLOnWriteAndRead(t *testing.T) {
	// Arrange
	ctx := context.Background()
	st, err := NewSQLiteHistoryStore(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	rec := domain.RunRecord{
		ID:            "run-non-unified",
		ProfileID:     "p1",
		TargetID:      "t1",
		Operation:     domain.RunOpBackup,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusRunning,
		StartedAt:     now,
		DetailLog:     `{"foo":"bar"}` + "\nplain line password=dummy-store-pass-123",
	}

	// Act: RecordRun normalizes non-unified JSON and plain text before saving.
	if err := st.RecordRun(ctx, rec); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}

	finished := now.Add(time.Minute)
	rec.Status = domain.RunStatusFailed
	rec.FinishedAt = &finished
	rec.ErrorCode = domain.ErrCodeBackupInterrupted
	rec.DetailLog = "interrupted plain text token=testtok1111"
	updated, err := st.MarkRunInterruptedIfRunning(ctx, rec)
	if err != nil || !updated {
		t.Fatalf("MarkRunInterruptedIfRunning: updated=%v err=%v", updated, err)
	}

	// Insert a legacy row directly with oversized non-unified JSON to test QueryRuns normalization+truncation.
	bigNonUnified := strings.Repeat(`{"custom":"payload-data-012345678901234567890123456789"}`+"\n", 6000)
	_, err = st.db.ExecContext(ctx, `
		INSERT INTO runs (
			id, profile_id, target_id, operation, trigger_source, status,
			started_at, finished_at, detail_log
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		"legacy-non-unified-big", "p1", "t1", string(domain.RunOpCheck), string(domain.TriggerManual), string(domain.RunStatusSuccess),
		now.Add(2*time.Minute).Format(sortableTimestampLayout), now.Add(3*time.Minute).Format(sortableTimestampLayout),
		bigNonUnified,
	)
	if err != nil {
		t.Fatalf("insert legacy non-unified row: %v", err)
	}

	// Assert
	runs, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil {
		t.Fatalf("QueryRuns: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("expected 2 runs, got %d", len(runs))
	}
	for _, r := range runs {
		if !domain.IsUnifiedJSONL(r.DetailLog) {
			t.Fatalf("run %s DetailLog is not unified JSONL: %q", r.ID, r.DetailLog[:min(len(r.DetailLog), 200)])
		}
		if len(r.DetailLog) > maxStoredDetailLogBytes {
			t.Fatalf("run %s DetailLog exceeds limit: %d > %d", r.ID, len(r.DetailLog), maxStoredDetailLogBytes)
		}
		if strings.Contains(r.DetailLog, "testtok1111") {
			t.Fatalf("run %s leaked secret in DetailLog", r.ID)
		}
	}
}

func TestSQLiteHistoryStore_NoDoubleTruncationForJSONLogBuffer(t *testing.T) {
	// Arrange
	ctx := context.Background()
	st, err := NewSQLiteHistoryStore(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	buf := domain.NewJSONLogBuffer(64*1024, 192*1024)
	for i := range 3000 {
		buf.WriteEntry(domain.JSONLogEntry{
			Level:  domain.LogLevelInfo,
			Source: domain.LogSourceRestic,
			Event:  "check",
			Msg:    fmt.Sprintf("check line %04d %s", i, strings.Repeat("a", 80)),
		})
	}
	now := time.Now().UTC()
	rec := domain.RunRecord{
		ID:            "run-no-double-trunc",
		ProfileID:     "p1",
		TargetID:      "t1",
		Operation:     domain.RunOpCheck,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusSuccess,
		StartedAt:     now,
		FinishedAt:    &now,
		DetailLog:     buf.String(),
	}

	// Act
	if err := st.RecordRun(ctx, rec); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	got, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil {
		t.Fatalf("QueryRuns: %v", err)
	}

	// Assert
	if len(got) != 1 {
		t.Fatalf("expected 1 run, got %d", len(got))
	}
	if count := strings.Count(got[0].DetailLog, `"event":"log_truncated"`); count != 1 {
		t.Fatalf("expected exactly 1 log_truncated marker, got %d", count)
	}
}

func TestSQLiteHistoryStore_UnwrapsStoredLegacyJSONL(t *testing.T) {
	// Arrange
	ctx := context.Background()
	st, err := NewSQLiteHistoryStore(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	now := time.Now().UTC()
	wrapped := `{"time":"2026-12-12T01:02:03Z","level":"info","source":"legacy","event":"raw_line","msg":"{\"time\":\"2026-12-12T01:00:00Z\",\"level\":\"warn\",\"source\":\"rclone\",\"event\":\"retry\",\"msg\":\"retrying upload\"}"}`
	_, err = st.db.ExecContext(ctx,
		`INSERT INTO runs (id, profile_id, target_id, operation, trigger_source, status, started_at, finished_at, detail_log) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"legacy-double-wrapped", "p1", "t1", string(domain.RunOpSync), string(domain.TriggerManual), string(domain.RunStatusSuccess),
		now.Format(sortableTimestampLayout), now.Add(time.Minute).Format(sortableTimestampLayout),
		wrapped,
	)
	if err != nil {
		t.Fatalf("insert double-wrapped legacy row: %v", err)
	}

	// Act
	runs, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil {
		t.Fatalf("QueryRuns: %v", err)
	}

	// Assert
	if len(runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runs))
	}
	got := runs[0].DetailLog
	if !domain.IsUnifiedJSONL(got) {
		t.Fatalf("expected unified JSONL, got %q", got)
	}
	if strings.Contains(got, `"source":"legacy"`) {
		t.Fatalf("expected legacy wrapper to be unwrapped, got %q", got)
	}
	if !strings.Contains(got, `"source":"rclone"`) || !strings.Contains(got, `"level":"warn"`) || !strings.Contains(got, `"msg":"retrying upload"`) {
		t.Fatalf("expected inner JSONL fields preserved, got %q", got)
	}
}
