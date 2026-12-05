package usecase

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

var secretRedactionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)("?(?:password|secret|token|client_secret|access_token|refresh_token)"?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,}]+)`),
	regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9\-._~+/]+=*`),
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

// ExportDiagnosticZIP creates a secret-redacted diagnostic ZIP bundle at outPath.
func (u *DiagnosticsUseCase) ExportDiagnosticZIP(ctx context.Context, outPath string, anonymizePaths bool) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}

	f, err := os.Create(outPath)
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	defer func() { _ = f.Close() }()

	zw := zip.NewWriter(f)
	defer func() { _ = zw.Close() }()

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
			return err
		}
	}

	if rawCfg, err := os.ReadFile(u.configStore.ConfigPath()); err == nil {
		if err := writeZipEntry(zw, "config.toml", sanitize(string(rawCfg))); err != nil {
			return err
		}
	} else {
		raw, _ := json.MarshalIndent(cfg, "", "  ")
		if err := writeZipEntry(zw, "config.json", sanitize(string(raw))); err != nil {
			return err
		}
	}

	if u.history != nil {
		runs, err := u.history.QueryRuns(ctx, domain.RunFilter{Limit: 200})
		if err == nil {
			raw, _ := json.MarshalIndent(runs, "", "  ")
			if err := writeZipEntry(zw, "recent_runs.json", sanitize(string(raw))); err != nil {
				return err
			}
		}
	}

	if u.logsDir != "" {
		entries, err := os.ReadDir(u.logsDir)
		if err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
					continue
				}
				raw, readErr := os.ReadFile(filepath.Join(u.logsDir, e.Name()))
				if readErr != nil {
					continue
				}
				if err := writeZipEntry(zw, filepath.Join("logs", e.Name()), sanitize(string(raw))); err != nil {
					return err
				}
			}
		}
	}

	return zw.Close()
}

// RedactDiagnosticText unconditionally strips secrets and optionally anonymizes home paths and usernames.
func RedactDiagnosticText(text string, anonymizePaths bool, homeDir, username string) string {
	out := text
	for _, re := range secretRedactionPatterns {
		out = re.ReplaceAllStringFunc(out, func(match string) string {
			if strings.HasPrefix(strings.ToLower(match), "bearer ") {
				return "Bearer [REDACTED]"
			}
			idx := strings.IndexAny(match, ":=")
			if idx < 0 {
				return "[REDACTED]"
			}
			return match[:idx+1] + " \"[REDACTED]\""
		})
	}
	if anonymizePaths {
		if homeDir != "" {
			out = strings.ReplaceAll(out, homeDir, "<HOME>")
		}
		if username != "" {
			out = strings.ReplaceAll(out, username, "<USER>")
		}
	}
	return out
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
