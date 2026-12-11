package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/tai-kun/kura/internal/core/domain"
)

const (
	maxQueryRunsLimit       = 1000
	maxQueryRunsOffset      = 100000
	maxStoredDetailLogBytes = 256 * 1024
	maxCachedRunQueries     = 32
	maxDeleteRunsChunkSize  = 250
	sortableTimestampLayout = "2006-01-02T15:04:05.000000000Z"
)

const selectRunsColumns = `SELECT id, profile_id, target_id, operation, trigger_source, status,
		started_at, finished_at, snapshot_id,
		files_new, files_changed, files_unmodified,
		bytes_added, bytes_processed, skipped_count,
		error_code, error_params_json, detail_log
		FROM runs`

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
	`CREATE INDEX IF NOT EXISTS idx_runs_started_at
		ON runs (started_at DESC);
	CREATE INDEX IF NOT EXISTS idx_runs_status_started
		ON runs (status, started_at DESC);`,
}

type runCacheKey struct {
	profileID string
	targetID  string
	operation domain.RunOperation
	status    domain.RunStatus
	limit     int
	offset    int
}

// SQLiteHistoryStore persists run history, rotation cursors, and update cache in WAL SQLite.
type SQLiteHistoryStore struct {
	db                *sql.DB
	stmtDataVersion   *sql.Stmt
	stmtQueryLatest   *sql.Stmt
	stmtQueryByStatus *sql.Stmt

	cacheMu           sync.RWMutex
	cachedDataVersion int64
	queryCache        map[runCacheKey][]domain.RunRecord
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

	s := &SQLiteHistoryStore{
		db:                db,
		cachedDataVersion: -1,
		queryCache:        make(map[runCacheKey][]domain.RunRecord),
	}
	if err := s.prepareStatements(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *SQLiteHistoryStore) prepareStatements(ctx context.Context) error {
	var err error
	if s.stmtDataVersion, err = s.db.PrepareContext(ctx, "PRAGMA data_version"); err != nil {
		return fmt.Errorf("prepare data_version: %w", err)
	}
	if s.stmtQueryLatest, err = s.db.PrepareContext(ctx, selectRunsColumns+" ORDER BY started_at DESC LIMIT ?"); err != nil {
		return fmt.Errorf("prepare latest runs query: %w", err)
	}
	if s.stmtQueryByStatus, err = s.db.PrepareContext(ctx, selectRunsColumns+" WHERE status = ? ORDER BY started_at DESC LIMIT ?"); err != nil {
		return fmt.Errorf("prepare status runs query: %w", err)
	}
	return nil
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
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "cache_size(-16000)")
	absPath := dbPath
	if resolved, err := filepath.Abs(dbPath); err == nil {
		absPath = resolved
	}
	return formatSQLiteFileURI(filepath.ToSlash(absPath), q)
}

func formatSQLiteFileURI(slashPath string, q url.Values) string {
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

// Close closes prepared statements and the underlying SQLite database connection.
func (s *SQLiteHistoryStore) Close() error {
	if s == nil {
		return nil
	}
	if s.stmtDataVersion != nil {
		_ = s.stmtDataVersion.Close()
	}
	if s.stmtQueryLatest != nil {
		_ = s.stmtQueryLatest.Close()
	}
	if s.stmtQueryByStatus != nil {
		_ = s.stmtQueryByStatus.Close()
	}
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *SQLiteHistoryStore) invalidateRunCache() {
	s.cacheMu.Lock()
	clear(s.queryCache)
	s.cacheMu.Unlock()
}

func (s *SQLiteHistoryStore) currentDataVersion(ctx context.Context) (int64, error) {
	var ver int64
	if err := s.stmtDataVersion.QueryRowContext(ctx).Scan(&ver); err != nil {
		return 0, err
	}
	return ver, nil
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
	prepareStoredDetailLog(&rec)

	var finishedAt sql.NullString
	if rec.FinishedAt != nil {
		finishedAt = sql.NullString{String: rec.FinishedAt.UTC().Format(sortableTimestampLayout), Valid: true}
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
		rec.StartedAt.UTC().Format(sortableTimestampLayout),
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
	if err == nil {
		s.invalidateRunCache()
	}
	return err
}

// MarkRunInterruptedIfRunning atomically transitions a still-running record to its reconciled terminal state.
// If the run already completed concurrently, it returns (false, nil) without overwriting the terminal record.
func (s *SQLiteHistoryStore) MarkRunInterruptedIfRunning(ctx context.Context, rec domain.RunRecord) (bool, error) {
	if err := domain.CheckRunRecordInvariants(rec); err != nil {
		return false, err
	}
	prepareStoredDetailLog(&rec)

	var finishedAt sql.NullString
	if rec.FinishedAt != nil {
		finishedAt = sql.NullString{String: rec.FinishedAt.UTC().Format(sortableTimestampLayout), Valid: true}
	}
	var errParamsJSON sql.NullString
	if len(rec.ErrorParams) > 0 {
		raw, err := json.Marshal(rec.ErrorParams)
		if err != nil {
			return false, fmt.Errorf("marshal error params: %w", err)
		}
		errParamsJSON = sql.NullString{String: string(raw), Valid: true}
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE runs
		SET status = ?,
		    finished_at = ?,
		    error_code = ?,
		    error_params_json = ?,
		    detail_log = ?
		WHERE id = ? AND status = ?
	`,
		string(rec.Status),
		finishedAt,
		nullStr(rec.ErrorCode),
		errParamsJSON,
		nullStr(rec.DetailLog),
		rec.ID,
		string(domain.RunStatusRunning),
	)
	if err != nil {
		return false, err
	}
	rows, _ := res.RowsAffected()
	if rows > 0 {
		s.invalidateRunCache()
		return true, nil
	}
	return false, nil
}

// DeleteRuns removes run history records matching the given IDs in a single transaction.
func (s *SQLiteHistoryStore) DeleteRuns(ctx context.Context, ids []string) (int, error) {
	unique := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin delete runs tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	var totalDeleted int64
	for start := 0; start < len(unique); start += maxDeleteRunsChunkSize {
		end := min(start+maxDeleteRunsChunkSize, len(unique))
		chunk := unique[start:end]

		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}

		res, err := tx.ExecContext(ctx, "DELETE FROM runs WHERE id IN ("+placeholders+")", args...) //nolint:gosec // placeholders are fixed "?" tokens
		if err != nil {
			return 0, fmt.Errorf("delete runs chunk: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("delete runs rows affected: %w", err)
		}
		totalDeleted += affected
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit delete runs tx: %w", err)
	}
	committed = true
	s.invalidateRunCache()
	return int(totalDeleted), nil
}

// QueryRuns returns filtered run records ordered newest-first.
func (s *SQLiteHistoryStore) QueryRuns(ctx context.Context, filter domain.RunFilter) ([]domain.RunRecord, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > maxQueryRunsLimit {
		limit = maxQueryRunsLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > maxQueryRunsOffset {
		offset = maxQueryRunsOffset
	}

	key := runCacheKey{
		profileID: filter.ProfileID,
		targetID:  filter.TargetID,
		operation: filter.Operation,
		status:    filter.Status,
		limit:     limit,
		offset:    offset,
	}

	dataVer, verErr := s.currentDataVersion(ctx)
	if verErr == nil {
		s.cacheMu.RLock()
		if dataVer == s.cachedDataVersion {
			if cached, ok := s.queryCache[key]; ok {
				out := cloneRunRecords(cached)
				s.cacheMu.RUnlock()
				return out, nil
			}
		}
		s.cacheMu.RUnlock()
	}

	rows, err := s.queryRunRows(ctx, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	results := make([]domain.RunRecord, 0, limit)
	finishedSlab := make([]time.Time, 0, limit)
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
		rec.StartedAt = parseRFC3339NanoFast(startedStr)
		if finishedAt.Valid {
			if parsed, ok := parseRFC3339NanoFastOK(finishedAt.String); ok {
				finishedSlab = append(finishedSlab, parsed)
				rec.FinishedAt = &finishedSlab[len(finishedSlab)-1]
			}
		}
		rec.SnapshotID = snapshotID.String
		rec.ErrorCode = errorCode.String
		rawDetail := detailLog.String
		if rawDetail != "" && !domain.IsUnifiedJSONL(rawDetail) {
			fallbackTime := rec.StartedAt
			if rec.FinishedAt != nil && !rec.FinishedAt.IsZero() {
				fallbackTime = *rec.FinishedAt
			}
			rawDetail = domain.NormalizeJSONL(rawDetail, domain.LogSourceLegacy, domain.LogLevelInfo, fallbackTime)
			if len(rawDetail) > maxStoredDetailLogBytes {
				rawDetail = domain.TruncateJSONL(rawDetail, maxStoredDetailLogBytes)
			}
		}
		rec.DetailLog = rawDetail
		if errorParamsJS.Valid && errorParamsJS.String != "" {
			var params map[string]any
			if err := json.Unmarshal([]byte(errorParamsJS.String), &params); err == nil {
				rec.ErrorParams = params
			}
		}
		results = append(results, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if verErr == nil {
		s.cacheMu.Lock()
		if dataVer != s.cachedDataVersion {
			clear(s.queryCache)
			s.cachedDataVersion = dataVer
		}
		if len(s.queryCache) >= maxCachedRunQueries {
			clear(s.queryCache)
		}
		s.queryCache[key] = cloneRunRecords(results)
		s.cacheMu.Unlock()
	}
	return results, nil
}

func (s *SQLiteHistoryStore) queryRunRows(ctx context.Context, key runCacheKey) (*sql.Rows, error) {
	if key.offset == 0 && key.profileID == "" && key.targetID == "" && key.operation == "" {
		if key.status == "" {
			return s.stmtQueryLatest.QueryContext(ctx, key.limit)
		}
		return s.stmtQueryByStatus.QueryContext(ctx, string(key.status), key.limit)
	}

	var where []string
	var args []any
	if key.profileID != "" {
		where = append(where, "profile_id = ?")
		args = append(args, key.profileID)
	}
	if key.targetID != "" {
		where = append(where, "target_id = ?")
		args = append(args, key.targetID)
	}
	if key.operation != "" {
		where = append(where, "operation = ?")
		args = append(args, string(key.operation))
	}
	if key.status != "" {
		where = append(where, "status = ?")
		args = append(args, string(key.status))
	}

	query := selectRunsColumns
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ") //nolint:gosec // parameterized placeholders only
	}
	query += " ORDER BY started_at DESC LIMIT ?"
	args = append(args, key.limit)
	if key.offset > 0 {
		query += " OFFSET ?"
		args = append(args, key.offset)
	}
	return s.db.QueryContext(ctx, query, args...)
}

func cloneRunRecords(src []domain.RunRecord) []domain.RunRecord {
	if len(src) == 0 {
		return []domain.RunRecord{}
	}
	dst := make([]domain.RunRecord, len(src))
	copy(dst, src)

	finishedCount := 0
	for i := range src {
		if src[i].FinishedAt != nil {
			finishedCount++
		}
	}
	timeSlab := make([]time.Time, finishedCount)
	tOff := 0
	for i := range dst {
		if dst[i].FinishedAt != nil {
			timeSlab[tOff] = *dst[i].FinishedAt
			dst[i].FinishedAt = &timeSlab[tOff]
			tOff++
		}
		if dst[i].ErrorParams != nil {
			dst[i].ErrorParams = maps.Clone(dst[i].ErrorParams)
		}
	}
	return dst
}

func parseRFC3339NanoFast(s string) time.Time {
	t, _ := parseRFC3339NanoFastOK(s)
	return t
}

func parseRFC3339NanoFastOK(s string) (time.Time, bool) {
	n := len(s)
	if n < 20 || s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		t, err := time.Parse(time.RFC3339Nano, s)
		return t, err == nil
	}
	y1, ok1 := parse2Digits(s[0], s[1])
	y2, ok2 := parse2Digits(s[2], s[3])
	mon, ok3 := parse2Digits(s[5], s[6])
	day, ok4 := parse2Digits(s[8], s[9])
	hr, ok5 := parse2Digits(s[11], s[12])
	minu, ok6 := parse2Digits(s[14], s[15])
	sec, ok7 := parse2Digits(s[17], s[18])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 ||
		mon < 1 || mon > 12 || day < 1 || day > 31 || hr > 23 || minu > 59 || sec > 59 {
		t, err := time.Parse(time.RFC3339Nano, s)
		return t, err == nil
	}

	idx := 19
	nsec := 0
	if idx < n && s[idx] == '.' {
		idx++
		fracStart := idx
		mult := 100_000_000
		for idx < n && s[idx] >= '0' && s[idx] <= '9' {
			if mult > 0 {
				nsec += int(s[idx]-'0') * mult
				mult /= 10
			}
			idx++
		}
		if idx == fracStart {
			t, err := time.Parse(time.RFC3339Nano, s)
			return t, err == nil
		}
	}

	if idx == n-1 && s[idx] == 'Z' {
		return time.Date(y1*100+y2, time.Month(mon), day, hr, minu, sec, nsec, time.UTC), true
	}

	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

func parse2Digits(hi, lo byte) (int, bool) {
	if hi < '0' || hi > '9' || lo < '0' || lo > '9' {
		return 0, false
	}
	return int(hi-'0')*10 + int(lo-'0'), true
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
	rec.CheckedAt = parseRFC3339NanoFast(checkedStr)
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

func prepareStoredDetailLog(rec *domain.RunRecord) {
	if rec.DetailLog == "" {
		return
	}
	if !domain.IsUnifiedJSONL(rec.DetailLog) {
		fallbackTime := rec.StartedAt
		if rec.FinishedAt != nil && !rec.FinishedAt.IsZero() {
			fallbackTime = *rec.FinishedAt
		}
		rec.DetailLog = domain.NormalizeJSONL(rec.DetailLog, domain.LogSourceLegacy, domain.LogLevelInfo, fallbackTime)
	}
	if len(rec.DetailLog) > maxStoredDetailLogBytes {
		rec.DetailLog = domain.TruncateJSONL(rec.DetailLog, maxStoredDetailLogBytes)
	}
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
