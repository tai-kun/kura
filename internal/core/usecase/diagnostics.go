package usecase

import (
	"archive/zip"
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
		raw, _ := json.MarshalIndent(health, "", "  ")
		if err := writeZipEntry(zw, "env_health.json", sanitize(string(raw))); err != nil {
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
		raw, _ := json.MarshalIndent(cfg, "", "  ")
		if err := writeZipEntry(zw, "config.json", sanitize(string(raw))); err != nil {
			_ = zw.Close()
			return err
		}
	}

	if u.history != nil {
		runs, err := u.history.QueryRuns(ctx, domain.RunFilter{Limit: 200})
		if err == nil {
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
		remaining := maxDiagTotalLogBytes - totalRead
		if remaining <= 0 {
			break
		}
		limit := int64(maxDiagLogFileBytes)
		if remaining < limit {
			limit = remaining
		}
		f, ferr := root.Open(name)
		if ferr != nil {
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, limit+1))
		_ = f.Close()
		if rerr != nil {
			continue
		}
		truncated := int64(len(raw)) > limit
		if truncated {
			raw = raw[:limit]
			if lastNL := strings.LastIndexByte(string(raw), '\n'); lastNL >= 0 {
				raw = raw[:lastNL]
			} else {
				raw = nil
			}
		}
		totalRead += int64(len(raw))
		content := domain.RedactJSONL(string(raw), sanitize)
		if truncated {
			omittedBytes := info.Size() - int64(len(raw))
			if omittedBytes < 1 {
				omittedBytes = 1
			}
			truncLine := domain.FormatJSONLogEntry(domain.JSONLogEntry{
				Time:   time.Now().UTC().Format(time.RFC3339Nano),
				Level:  domain.LogLevelWarn,
				Source: domain.LogSourceKura,
				Event:  "log_truncated",
				Msg:    fmt.Sprintf("diagnostic log file truncated at %d byte limit", limit),
				Attrs:  map[string]any{"omitted_bytes": omittedBytes},
			})
			if content == "" {
				content = truncLine
			} else {
				content += "\n" + truncLine
			}
		}
		if err := writeZipEntry(zw, filepath.Join("logs", name), content); err != nil {
			return err
		}
	}
	return nil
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

func sanitizeRunRecords(runs []domain.RunRecord, sanitize func(string) string) []domain.RunRecord {
	out := make([]domain.RunRecord, len(runs))
	for i, r := range runs {
		r.ID = sanitize(r.ID)
		r.ProfileID = sanitize(r.ProfileID)
		r.TargetID = sanitize(r.TargetID)
		r.SnapshotID = sanitize(r.SnapshotID)
		r.ErrorCode = sanitize(r.ErrorCode)
		if len(r.ErrorParams) > 0 {
			if m, ok := sanitizeAnyValue(r.ErrorParams, sanitize).(map[string]any); ok {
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

func sanitizeAnyValue(v any, sanitize func(string) string) any {
	switch tv := v.(type) {
	case string:
		return sanitize(tv)
	case []string:
		cp := make([]string, len(tv))
		for i, item := range tv {
			cp[i] = sanitize(item)
		}
		return cp
	case []any:
		cp := make([]any, len(tv))
		for i, item := range tv {
			cp[i] = sanitizeAnyValue(item, sanitize)
		}
		return cp
	case map[string]any:
		cp := make(map[string]any, len(tv))
		for k, val := range tv {
			cp[k] = sanitizeAnyValue(val, sanitize)
		}
		return cp
	default:
		return v
	}
}
