//declscope:namespace sqliteHistory

package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
)

func BenchmarkSQLiteQueryRuns(b *testing.B) {
	ctx := context.Background()
	dbPath := filepath.Join(b.TempDir(), "history.db")
	st, err := NewSQLiteHistoryStore(ctx, dbPath)
	if err != nil {
		b.Fatalf("NewSQLiteHistoryStore failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatalf("begin tx: %v", err)
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO runs (
			id, profile_id, target_id, operation, trigger_source, status,
			started_at, finished_at, snapshot_id,
			files_new, files_changed, files_unmodified,
			bytes_added, bytes_processed, skipped_count,
			error_code, error_params_json, detail_log
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		b.Fatalf("prepare insert: %v", err)
	}
	defer func() { _ = stmt.Close() }()

	baseTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	statuses := []domain.RunStatus{
		domain.RunStatusSuccess,
		domain.RunStatusSuccess,
		domain.RunStatusSuccess,
		domain.RunStatusWarning,
		domain.RunStatusFailed,
	}
	for i := range 10000 {
		started := baseTime.Add(time.Duration(i) * time.Minute)
		finished := started.Add(15 * time.Second)
		status := statuses[i%len(statuses)]
		if _, err := stmt.ExecContext(ctx,
			fmt.Sprintf("run-%05d", i),
			fmt.Sprintf("profile-%d", i%5),
			fmt.Sprintf("target-%d", i%3),
			string(domain.RunOpBackup),
			string(domain.TriggerSchedule),
			string(status),
			started.Format(time.RFC3339Nano),
			finished.Format(time.RFC3339Nano),
			fmt.Sprintf("snap%08x", i),
			i%50,
			i%10,
			1000,
			int64(i*1024),
			int64(i*4096),
			0,
			nil,
			nil,
			nil,
		); err != nil {
			b.Fatalf("insert row %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit tx: %v", err)
	}

	b.Run("UnfilteredLatest100", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			runs, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 100})
			if err != nil {
				b.Fatalf("QueryRuns failed: %v", err)
			}
			if len(runs) != 100 {
				b.Fatalf("expected 100 runs, got %d", len(runs))
			}
		}
	})

	b.Run("FilterByStatusLatest100", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			runs, err := st.QueryRuns(ctx, domain.RunFilter{Status: domain.RunStatusFailed, Limit: 100})
			if err != nil {
				b.Fatalf("QueryRuns failed: %v", err)
			}
			if len(runs) != 100 {
				b.Fatalf("expected 100 runs, got %d", len(runs))
			}
		}
	})

	b.Run("ColdUnfilteredLatest100", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			st.invalidateRunCache()
			runs, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 100})
			if err != nil {
				b.Fatalf("QueryRuns failed: %v", err)
			}
			if len(runs) != 100 {
				b.Fatalf("expected 100 runs, got %d", len(runs))
			}
		}
	})
}
