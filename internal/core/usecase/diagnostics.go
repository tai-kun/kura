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

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

const (
	maxDiagLogFileBytes  = 10 * 1024 * 1024
	maxDiagTotalLogBytes = 32 * 1024 * 1024
)

var (
	kvSecretRe = regexp.MustCompile(
		`(?i)((?:\\?["'])?(?:password|passphrase|secret|token|client_secret|access_token|refresh_token|api_key|apikey|private_key|credential|restic_password|aws_secret_access_key|rclone_config_pass)(?:\\?["'])?\s*[:=]\s*)(\\"(?:\\.|[^"\\])*\\"|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,}"\\]+)`,
	)
	authHeaderRe = regexp.MustCompile(
		`(?i)\b(Authorization\s*:\s*(?:Bearer|Basic)\s+|Bearer\s+|Basic\s+)([A-Za-z0-9\-._~+/=]+)`,
	)
	sensitiveHeaderRe = regexp.MustCompile(
		`(?im)^((?:Cookie|Set-Cookie|X-API-Key)\s*:\s*)(.+)$`,
	)
	urlCredsRe = regexp.MustCompile(
		`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s:@]+):([^/\s@]+)@`,
	)
	pemPrivateKeyRe = regexp.MustCompile(
		`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`,
	)
	knownTokensRe = regexp.MustCompile(
		`\b(?:ya29\.[A-Za-z0-9\-._~+/]+|1//[A-Za-z0-9\-._~+/]+|ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})\b`,
	)
)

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
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "out_path"})
	}
	if info, err := os.Lstat(cleanOut); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return domain.NewCodedError(domain.ErrCodeIO, map[string]any{"detail": "refusing to overwrite symbolic link"})
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}

	outDir := filepath.Dir(cleanOut)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}

	tmp, err := os.CreateTemp(outDir, ".kura-diag-*.zip.tmp")
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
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
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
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
			raw, _ := json.MarshalIndent(runs, "", "  ")
			if err := writeZipEntry(zw, "recent_runs.json", sanitize(string(raw))); err != nil {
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
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	if err := tmp.Sync(); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	if err := tmp.Close(); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	if err := os.Rename(tmpPath, cleanOut); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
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
		raw, rerr := io.ReadAll(io.LimitReader(f, limit))
		_ = f.Close()
		if rerr != nil {
			continue
		}
		totalRead += int64(len(raw))
		if err := writeZipEntry(zw, filepath.Join("logs", name), sanitize(string(raw))); err != nil {
			return err
		}
	}
	return nil
}

// RedactDiagnosticText unconditionally strips secrets and optionally anonymizes home paths, hostnames, and usernames.
func RedactDiagnosticText(text string, anonymizePaths bool, homeDir, username string) string {
	out := pemPrivateKeyRe.ReplaceAllString(text, "[REDACTED PEM PRIVATE KEY]")
	out = urlCredsRe.ReplaceAllString(out, "${1}[REDACTED]:[REDACTED]@")
	out = sensitiveHeaderRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = authHeaderRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = kvSecretRe.ReplaceAllStringFunc(out, func(match string) string {
		idx := strings.IndexAny(match, ":=")
		if idx < 0 {
			return "[REDACTED]"
		}
		if strings.Contains(match[:idx], `\"`) {
			return match[:idx+1] + `\"[REDACTED]\"`
		}
		return match[:idx+1] + ` "[REDACTED]"`
	})
	out = knownTokensRe.ReplaceAllString(out, "[REDACTED]")

	if anonymizePaths {
		if homeDir != "" {
			variants := homeDirVariants(homeDir)
			for _, v := range variants {
				out = replacePathVariant(out, v, "<HOME>")
			}
		}
		if hostname, err := os.Hostname(); err == nil && len(hostname) >= 3 {
			out = strings.ReplaceAll(out, hostname, "<HOST>")
		}
		if len(username) >= 3 {
			out = strings.ReplaceAll(out, username, "<USER>")
		}
	}
	return out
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
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": fmt.Sprintf("zip create %s: %v", name, err)})
	}
	if _, err := w.Write([]byte(content)); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": fmt.Sprintf("zip write %s: %v", name, err)})
	}
	return nil
}
