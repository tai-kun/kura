package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

const (
	maxDiagLogFileBytes  = 10 * 1024 * 1024
	maxDiagTotalLogBytes = 32 * 1024 * 1024
	maxAnonymizerEntries = 64
)

var (
	cachedHostname      = sync.OnceValues(os.Hostname)
	anonymizerCache     sync.Map
	anonymizerCacheSize atomic.Int32
)

type anonymizerKey struct {
	homeDir  string
	hostname string
	username string
}

type anonymizerPlan struct {
	targets        []string
	replacements   []string
	replacer       *strings.Replacer
	safeSequential bool
}

// DiagnosticsUseCase generates redacted diagnostic ZIP bundles for troubleshooting.
type DiagnosticsUseCase struct {
	configStore port.ConfigStore
	history     port.HistoryStore
	envChecker  port.EnvChecker
	logsDir     string
	appVersion  string
}

// NewDiagnosticsUseCase creates a DiagnosticsUseCase.
func NewDiagnosticsUseCase(
	configStore port.ConfigStore,
	history port.HistoryStore,
	envChecker port.EnvChecker,
	logsDir string,
	appVersion string,
) *DiagnosticsUseCase {
	return &DiagnosticsUseCase{
		configStore: configStore,
		history:     history,
		envChecker:  envChecker,
		logsDir:     logsDir,
		appVersion:  appVersion,
	}
}

// ExportDiagnosticZIP creates a secret-redacted diagnostic ZIP bundle atomically with 0600 permissions.
func (u *DiagnosticsUseCase) ExportDiagnosticZIP(ctx context.Context, outPath string, anonymizePaths bool) error {
	cleanOut := filepath.Clean(strings.TrimSpace(outPath))
	if cleanOut == "" || cleanOut == "." {
		return domain.InvalidField("out_path", "output path is required")
	}
	if info, err := os.Lstat(cleanOut); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return domain.IOError(nil, "refusing to overwrite symbolic link")
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}

	outDir := filepath.Dir(cleanOut)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return domain.IOError(err, err.Error())
	}

	tmp, err := os.CreateTemp(outDir, ".kura-diag-*.zip.tmp")
	if err != nil {
		return domain.IOError(err, err.Error())
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return domain.IOError(err, err.Error())
	}

	zw := zip.NewWriter(tmp)

	homeDir, _ := os.UserHomeDir()
	username := ""
	if cur, err := user.Current(); err == nil {
		username = cur.Username
	}
	sanitize := func(text string) string {
		return RedactDiagnosticText(text, anonymizePaths, homeDir, username)
	}

	if u.envChecker != nil {
		health := u.envChecker.Check(ctx, cfg, u.appVersion)
		encoded, _ := marshalSanitizedJSON(health, sanitize)
		if err := writeZipEntry(zw, "env_health.json", encoded); err != nil {
			_ = zw.Close()
			return err
		}
	}

	if rawCfg, err := os.ReadFile(u.configStore.ConfigPath()); err == nil {
		if err := writeZipEntry(zw, "config.toml", sanitize(string(rawCfg))); err != nil {
			_ = zw.Close()
			return err
		}
	} else {
		encoded, _ := marshalSanitizedJSON(cfg, sanitize)
		if err := writeZipEntry(zw, "config.json", encoded); err != nil {
			_ = zw.Close()
			return err
		}
	}

	if u.history != nil {
		runs, err := u.history.QueryRuns(ctx, domain.RunFilter{Limit: 200})
		if err != nil {
			errPayload, _ := json.MarshalIndent(map[string]string{
				"error": domain.RedactSecrets(err.Error()),
			}, "", "  ")
			if err := writeZipEntry(zw, "recent_runs.json", string(errPayload)); err != nil {
				_ = zw.Close()
				return err
			}
		} else {
			sanitizedRuns := sanitizeRunRecords(runs, sanitize)
			raw, _ := json.MarshalIndent(sanitizedRuns, "", "  ")
			if err := writeZipEntry(zw, "recent_runs.json", string(raw)); err != nil {
				_ = zw.Close()
				return err
			}
		}
	}

	if u.logsDir != "" {
		if err := writeLogsToZip(zw, u.logsDir, sanitize); err != nil {
			_ = zw.Close()
			return err
		}
	}

	if err := zw.Close(); err != nil {
		return domain.IOError(err, err.Error())
	}
	if err := tmp.Sync(); err != nil {
		return domain.IOError(err, err.Error())
	}
	if err := tmp.Close(); err != nil {
		return domain.IOError(err, err.Error())
	}
	if err := os.Rename(tmpPath, cleanOut); err != nil {
		return domain.IOError(err, err.Error())
	}
	committed = true
	return nil
}

func writeLogsToZip(zw *zip.Writer, logsDir string, sanitize func(string) string) error {
	return writeLogsToZipWithLimits(zw, logsDir, sanitize, maxDiagLogFileBytes, maxDiagTotalLogBytes)
}

func writeLogsToZipWithLimits(zw *zip.Writer, logsDir string, sanitize func(string) string, maxFileBytes, maxTotalBytes int64) error {
	root, err := os.OpenRoot(logsDir)
	if err != nil {
		return nil //nolint:nilerr // missing logs directory is non-fatal for diagnostics
	}
	defer func() { _ = root.Close() }()

	dirFile, err := root.Open(".")
	if err != nil {
		return nil //nolint:nilerr // unreadable logs directory is non-fatal
	}
	entries, err := dirFile.ReadDir(-1)
	_ = dirFile.Close()
	if err != nil {
		return nil //nolint:nilerr // unreadable logs directory is non-fatal
	}

	var totalRead int64
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		info, lerr := root.Lstat(name)
		if lerr != nil || !info.Mode().IsRegular() {
			continue
		}
		remaining := maxTotalBytes - totalRead
		if remaining <= 0 {
			break
		}
		limit := maxFileBytes
		if remaining < limit {
			limit = remaining
		}
		f, ferr := root.Open(name)
		if ferr != nil {
			continue
		}
		raw, truncated, omittedBytes, rerr := readLatestLogTail(f, info.Size(), limit)
		_ = f.Close()
		if rerr != nil {
			continue
		}
		totalRead += int64(len(raw))
		content := domain.RedactJSONL(string(raw), sanitize)
		if truncated {
			if omittedBytes < 1 {
				omittedBytes = 1
			}
			truncLine := domain.FormatJSONLogEntry(domain.JSONLogEntry{
				Time:   time.Now().UTC().Format(time.RFC3339Nano),
				Level:  domain.LogLevelWarn,
				Source: domain.LogSourceKura,
				Event:  "log_truncated",
				Msg:    fmt.Sprintf("diagnostic log file truncated to latest %d bytes", limit),
				Attrs:  map[string]any{"omitted_bytes": omittedBytes},
			})
			if content == "" {
				content = truncLine
			} else {
				content = truncLine + "\n" + content
			}
		}
		if err := writeZipEntry(zw, filepath.Join("logs", name), content); err != nil {
			return err
		}
	}
	return nil
}

func readLatestLogTail(f *os.File, fileSize, limit int64) ([]byte, bool, int64, error) {
	if fileSize > limit {
		offset := fileSize - limit
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, false, 0, err
		}
		raw, err := io.ReadAll(io.LimitReader(f, limit))
		if err != nil {
			return nil, false, 0, err
		}
		raw, dropped := dropLeadingPartialLine(raw)
		return raw, true, offset + dropped, nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, 0, err
	}
	if int64(len(raw)) > limit {
		offset := int64(len(raw)) - limit
		raw, dropped := dropLeadingPartialLine(raw[offset:])
		return raw, true, offset + dropped, nil
	}
	return raw, false, 0, nil
}

func dropLeadingPartialLine(raw []byte) ([]byte, int64) {
	if firstNL := bytes.IndexByte(raw, '\n'); firstNL >= 0 {
		return raw[firstNL+1:], int64(firstNL + 1)
	}
	return nil, int64(len(raw))
}

// RedactDiagnosticText unconditionally strips secrets and optionally anonymizes home paths, hostnames, and usernames.
func RedactDiagnosticText(text string, anonymizePaths bool, homeDir, username string) string {
	out := domain.RedactSecrets(text)
	if anonymizePaths {
		out = applyAnonymization(out, homeDir, username)
	}
	return out
}

func applyAnonymization(out, homeDir, username string) string {
	hostname := ""
	if h, err := cachedHostname(); err == nil && len(h) >= 3 {
		hostname = h
	}
	if len(username) < 3 {
		username = ""
	}
	if homeDir == "" && hostname == "" && username == "" {
		return out
	}

	if runtime.GOOS == "windows" {
		if homeDir != "" {
			for _, v := range homeDirVariants(homeDir) {
				out = replacePathVariant(out, v, "<HOME>")
			}
		}
		if hostname == "" && username == "" {
			return out
		}
		plan := loadAnonymizerPlan(anonymizerKey{hostname: hostname, username: username})
		return executeAnonymizerPlan(out, plan)
	}

	plan := loadAnonymizerPlan(anonymizerKey{
		homeDir:  homeDir,
		hostname: hostname,
		username: username,
	})
	return executeAnonymizerPlan(out, plan)
}

func loadAnonymizerPlan(key anonymizerKey) *anonymizerPlan {
	if cached, ok := anonymizerCache.Load(key); ok {
		if plan, ok := cached.(*anonymizerPlan); ok {
			return plan
		}
	}
	plan := buildAnonymizerPlan(key)
	if anonymizerCacheSize.Load() < maxAnonymizerEntries {
		if _, loaded := anonymizerCache.LoadOrStore(key, plan); !loaded {
			anonymizerCacheSize.Add(1)
		}
	}
	return plan
}

func buildAnonymizerPlan(key anonymizerKey) *anonymizerPlan {
	var targets []string
	var replacements []string
	var pairs []string
	if key.homeDir != "" {
		for _, v := range homeDirVariants(key.homeDir) {
			targets = append(targets, v)
			replacements = append(replacements, "<HOME>")
			pairs = append(pairs, v, "<HOME>")
		}
	}
	if key.hostname != "" {
		targets = append(targets, key.hostname)
		replacements = append(replacements, "<HOST>")
		pairs = append(pairs, key.hostname, "<HOST>")
	}
	if key.username != "" {
		targets = append(targets, key.username)
		replacements = append(replacements, "<USER>")
		pairs = append(pairs, key.username, "<USER>")
	}
	safeSeq := true
	for i := 0; i < len(replacements); i++ {
		for j := i + 1; j < len(targets); j++ {
			if strings.Contains(replacements[i], targets[j]) {
				safeSeq = false
				break
			}
		}
		if !safeSeq {
			break
		}
	}
	var replacer *strings.Replacer
	if len(pairs) > 0 {
		replacer = strings.NewReplacer(pairs...)
	}
	return &anonymizerPlan{
		targets:        targets,
		replacements:   replacements,
		replacer:       replacer,
		safeSequential: safeSeq,
	}
}

func executeAnonymizerPlan(out string, plan *anonymizerPlan) string {
	if plan == nil || len(plan.targets) == 0 {
		return out
	}
	if plan.safeSequential {
		for i, target := range plan.targets {
			if strings.Contains(out, target) {
				out = strings.ReplaceAll(out, target, plan.replacements[i])
			}
		}
		return out
	}
	anyFound := false
	for _, target := range plan.targets {
		if strings.Contains(out, target) {
			anyFound = true
			break
		}
	}
	if !anyFound || plan.replacer == nil {
		return out
	}
	return plan.replacer.Replace(out)
}

func homeDirVariants(homeDir string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	add(strings.ReplaceAll(homeDir, `\`, `\\`))
	add(homeDir)
	add(filepath.ToSlash(homeDir))
	return out
}

func replacePathVariant(text, target, replacement string) string {
	if runtime.GOOS == "windows" {
		re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(target))
		if err == nil {
			return re.ReplaceAllString(text, replacement)
		}
	}
	return strings.ReplaceAll(text, target, replacement)
}

func writeZipEntry(zw *zip.Writer, name, content string) error {
	w, err := zw.Create(filepath.ToSlash(name))
	if err != nil {
		return domain.IOError(err, fmt.Sprintf("zip create %s: %v", name, err))
	}
	if _, err := w.Write([]byte(content)); err != nil {
		return domain.IOError(err, fmt.Sprintf("zip write %s: %v", name, err))
	}
	return nil
}

func marshalSanitizedJSON(v any, sanitize func(string) string) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "{}", err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var decoded any
	if err := dec.Decode(&decoded); err != nil {
		return "{}", err
	}
	sanitized := domain.TransformJSONValue(decoded, sanitize)
	out, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return "{}", err
	}
	return string(out), nil
}

func sanitizeRunRecords(runs []domain.RunRecord, sanitize func(string) string) []domain.RunRecord {
	out := make([]domain.RunRecord, len(runs))
	for i, r := range runs {
		r.ID = sanitize(r.ID)
		r.ProfileID = sanitize(r.ProfileID)
		r.TargetID = sanitize(r.TargetID)
		r.SnapshotID = sanitize(r.SnapshotID)
		r.ErrorCode = sanitize(r.ErrorCode)
		if len(r.ErrorParams) > 0 {
			if m, ok := domain.TransformJSONValue(r.ErrorParams, sanitize).(map[string]any); ok {
				r.ErrorParams = m
			}
		}
		if r.DetailLog != "" {
			r.DetailLog = domain.RedactJSONL(r.DetailLog, sanitize)
		}
		out[i] = r
	}
	return out
}
