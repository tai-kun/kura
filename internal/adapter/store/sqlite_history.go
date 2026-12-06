package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/tai-kun/kura/internal/core/domain"
)

const (
	maxQueryRunsLimit       = 1000
	maxQueryRunsOffset      = 100000
	maxStoredDetailLogBytes = 256 * 1024
)

var sqliteMigrations = []string{
	`CREATE TABLE IF NOT EXISTS runs (
		id                TEXT PRIMARY KEY,
		profile_id        TEXT NOT NULL,
		target_id         TEXT NOT NULL,
		operation         TEXT NOT NULL,
		trigger_source    TEXT NOT NULL,
		status            TEXT NOT NULL,
		started_at        TEXT NOT NULL,
		finished_at       TEXT,
		snapshot_id       TEXT,
		files_new         INTEGER DEFAULT 0,
		files_changed     INTEGER DEFAULT 0,
		files_unmodified  INTEGER DEFAULT 0,
		bytes_added       INTEGER DEFAULT 0,
		bytes_processed   INTEGER DEFAULT 0,
		skipped_count     INTEGER DEFAULT 0,
		error_code        TEXT,
		error_params_json TEXT,
		detail_log        TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_runs_profile_target_started
		ON runs (profile_id, target_id, started_at DESC);
	CREATE TABLE IF NOT EXISTS cursors (
		key        TEXT PRIMARY KEY,
		value      TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS update_cache (
		id             INTEGER PRIMARY KEY CHECK (id = 1),
		latest_version TEXT NOT NULL,
		release_url    TEXT NOT NULL,
		release_notes  TEXT NOT NULL,
		assets_json    TEXT NOT NULL,
		checked_at     TEXT NOT NULL
	);`,
}

// SQLiteHistoryStore persists run history, rotation cursors, and update cache in WAL SQLite.
type SQLiteHistoryStore struct {
	db *sql.DB
}

// NewSQLiteHistoryStore opens or initializes the SQLite database in WAL mode.
func NewSQLiteHistoryStore(ctx context.Context, dbPath string) (*SQLiteHistoryStore, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create history dir: %w", err)
	}
	ensureDBFileMode(dbPath)

	dsn := buildSQLiteDSN(dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	// Single writer connection prevents intra-process SQLITE_BUSY while WAL permits cross-process readers.
	db.SetMaxOpenConns(1)

	if err := migrateSQLite(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	chmodSQLiteFiles(dbPath)

	return &SQLiteHistoryStore{db: db}, nil
}

func buildSQLiteDSN(dbPath string) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "trusted_schema(OFF)")
	q.Add("_pragma", "secure_delete(ON)")
	q.Add("_pragma", "journal_size_limit(67108864)")
	absPath := dbPath
	if resolved, err := filepath.Abs(dbPath); err == nil {
		absPath = resolved
	}
	slashPath := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	u := &url.URL{
		Scheme:   "file",
		Path:     slashPath,
		RawQuery: q.Encode(),
	}
	return u.String()
}

func ensureDBFileMode(dbPath string) {
	f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // app-managed history.db in 0700 data dir
	if err == nil {
		_ = f.Close()
	}
	_ = os.Chmod(dbPath, 0o600)
}

func chmodSQLiteFiles(dbPath string) {
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if _, err := os.Stat(p); err == nil {
			_ = os.Chmod(p, 0o600)
		}
	}
}

// Close closes the underlying SQLite database connection.
func (s *SQLiteHistoryStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func migrateSQLite(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read user_version: %w", err)
	}
	for i := version; i < len(sqliteMigrations); i++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, sqliteMigrations[i]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("exec migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("bump user_version %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", i+1, err)
		}
	}
	return nil
}

// RecordRun inserts or updates a run execution record after enforcing domain invariants.
func (s *SQLiteHistoryStore) RecordRun(ctx context.Context, rec domain.RunRecord) error {
	if err := domain.CheckRunRecordInvariants(rec); err != nil {
		return err
	}
	if len(rec.DetailLog) > maxStoredDetailLogBytes {
		rec.DetailLog = rec.DetailLog[:maxStoredDetailLogBytes]
	}

	var finishedAt sql.NullString
	if rec.FinishedAt != nil {
		finishedAt = sql.NullString{String: rec.FinishedAt.UTC().Format(time.RFC3339Nano), Valid: true}
	}
	var errParamsJSON sql.NullString
	if len(rec.ErrorParams) > 0 {
		raw, err := json.Marshal(rec.ErrorParams)
		if err != nil {
			return fmt.Errorf("marshal error params: %w", err)
		}
		errParamsJSON = sql.NullString{String: string(raw), Valid: true}
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO runs (
			id, profile_id, target_id, operation, trigger_source, status,
			started_at, finished_at, snapshot_id,
			files_new, files_changed, files_unmodified,
			bytes_added, bytes_processed, skipped_count,
			error_code, error_params_json, detail_log
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			finished_at = excluded.finished_at,
			snapshot_id = excluded.snapshot_id,
			files_new = excluded.files_new,
			files_changed = excluded.files_changed,
			files_unmodified = excluded.files_unmodified,
			bytes_added = excluded.bytes_added,
			bytes_processed = excluded.bytes_processed,
			skipped_count = excluded.skipped_count,
			error_code = excluded.error_code,
			error_params_json = excluded.error_params_json,
			detail_log = excluded.detail_log
	`,
		rec.ID,
		rec.ProfileID,
		rec.TargetID,
		string(rec.Operation),
		string(rec.TriggerSource),
		string(rec.Status),
		rec.StartedAt.UTC().Format(time.RFC3339Nano),
		finishedAt,
		nullStr(rec.SnapshotID),
		rec.FilesNew,
		rec.FilesChanged,
		rec.FilesUnmodified,
		rec.BytesAdded,
		rec.BytesProcessed,
		rec.SkippedCount,
		nullStr(rec.ErrorCode),
		errParamsJSON,
		nullStr(rec.DetailLog),
	)
	return err
}

// QueryRuns returns filtered run records ordered newest-first.
func (s *SQLiteHistoryStore) QueryRuns(ctx context.Context, filter domain.RunFilter) ([]domain.RunRecord, error) {
	var where []string
	var args []any

	if filter.ProfileID != "" {
		where = append(where, "profile_id = ?")
		args = append(args, filter.ProfileID)
	}
	if filter.TargetID != "" {
		where = append(where, "target_id = ?")
		args = append(args, filter.TargetID)
	}
	if filter.Operation != "" {
		where = append(where, "operation = ?")
		args = append(args, string(filter.Operation))
	}
	if filter.Status != "" {
		where = append(where, "status = ?")
		args = append(args, string(filter.Status))
	}

	query := `SELECT id, profile_id, target_id, operation, trigger_source, status,
		started_at, finished_at, snapshot_id,
		files_new, files_changed, files_unmodified,
		bytes_added, bytes_processed, skipped_count,
		error_code, error_params_json, detail_log
		FROM runs`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ") //nolint:gosec // parameterized placeholders only
	}
	query += " ORDER BY started_at DESC"

	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > maxQueryRunsLimit {
		limit = maxQueryRunsLimit
	}
	query += " LIMIT ?"
	args = append(args, limit)

	offset := filter.Offset
	if offset > 0 {
		if offset > maxQueryRunsOffset {
			offset = maxQueryRunsOffset
		}
		query += " OFFSET ?"
		args = append(args, offset)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	results := []domain.RunRecord{}
	for rows.Next() {
		var (
			rec           domain.RunRecord
			op, trig, st  string
			startedStr    string
			finishedAt    sql.NullString
			snapshotID    sql.NullString
			errorCode     sql.NullString
			errorParamsJS sql.NullString
			detailLog     sql.NullString
		)
		if err := rows.Scan(
			&rec.ID, &rec.ProfileID, &rec.TargetID, &op, &trig, &st,
			&startedStr, &finishedAt, &snapshotID,
			&rec.FilesNew, &rec.FilesChanged, &rec.FilesUnmodified,
			&rec.BytesAdded, &rec.BytesProcessed, &rec.SkippedCount,
			&errorCode, &errorParamsJS, &detailLog,
		); err != nil {
			return nil, err
		}
		rec.Operation = domain.RunOperation(op)
		rec.TriggerSource = domain.TriggerSource(trig)
		rec.Status = domain.RunStatus(st)
		rec.StartedAt, _ = time.Parse(time.RFC3339Nano, startedStr)
		if finishedAt.Valid {
			if parsed, err := time.Parse(time.RFC3339Nano, finishedAt.String); err == nil {
				rec.FinishedAt = &parsed
			}
		}
		rec.SnapshotID = snapshotID.String
		rec.ErrorCode = errorCode.String
		rec.DetailLog = detailLog.String
		if errorParamsJS.Valid && errorParamsJS.String != "" {
			var params map[string]any
			if err := json.Unmarshal([]byte(errorParamsJS.String), &params); err == nil {
				rec.ErrorParams = params
			}
		}
		results = append(results, rec)
	}
	return results, rows.Err()
}

// GetCursor retrieves a persisted cursor value by key, returning empty string if not found.
func (s *SQLiteHistoryStore) GetCursor(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM cursors WHERE key = ?", key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

// SetCursor inserts or updates a persisted cursor value.
func (s *SQLiteHistoryStore) SetCursor(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cursors (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, key, value, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// GetUpdateCache returns the cached GitHub release metadata, or nil if no cache entry exists.
func (s *SQLiteHistoryStore) GetUpdateCache(ctx context.Context) (*domain.UpdateCacheRecord, error) {
	var (
		rec        domain.UpdateCacheRecord
		assetsJSON string
		checkedStr string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT latest_version, release_url, release_notes, assets_json, checked_at
		FROM update_cache WHERE id = 1
	`).Scan(&rec.LatestVersion, &rec.ReleaseURL, &rec.ReleaseNotes, &assetsJSON, &checkedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if assetsJSON != "" {
		if err := json.Unmarshal([]byte(assetsJSON), &rec.Assets); err != nil {
			return nil, fmt.Errorf("unmarshal cached assets: %w", err)
		}
	}
	rec.CheckedAt, _ = time.Parse(time.RFC3339Nano, checkedStr)
	return &rec, nil
}

// SetUpdateCache upserts the single update cache row.
func (s *SQLiteHistoryStore) SetUpdateCache(ctx context.Context, rec domain.UpdateCacheRecord) error {
	assetsJSON, err := json.Marshal(rec.Assets)
	if err != nil {
		return fmt.Errorf("marshal assets: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO update_cache (id, latest_version, release_url, release_notes, assets_json, checked_at)
		VALUES (1, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			latest_version = excluded.latest_version,
			release_url = excluded.release_url,
			release_notes = excluded.release_notes,
			assets_json = excluded.assets_json,
			checked_at = excluded.checked_at
	`,
		rec.LatestVersion,
		rec.ReleaseURL,
		rec.ReleaseNotes,
		string(assetsJSON),
		rec.CheckedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func nullStr(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

// AdvanceCursor performs a linearizable read-modify-write update on a cursor using BEGIN IMMEDIATE.
func (s *SQLiteHistoryStore) AdvanceCursor(ctx context.Context, key string, computeNext func(prev string) string) (string, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	var prev string
	err = conn.QueryRowContext(ctx, "SELECT value FROM cursors WHERE key = ?", key).Scan(&prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	next := computeNext(prev)
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO cursors (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, key, next, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return "", err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return "", err
	}
	committed = true
	return next, nil
}
