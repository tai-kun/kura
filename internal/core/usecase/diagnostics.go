package usecase

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

var secretRedactionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(password|passwd|secret|client_secret|token|access_token|refresh_token|authorization)\s*[:=]\s*["']?[^\s"',}]+["']?`),
	regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9\-._~+/]+=*`),
}

// DiagnosticsUseCase builds secret-redacted diagnostic ZIP bundles for troubleshooting.
type DiagnosticsUseCase struct {
	configStore port.ConfigStore
	history     port.HistoryStore
	envChecker  port.EnvChecker
	logDir      string
	appVersion  string
}

// NewDiagnosticsUseCase creates a DiagnosticsUseCase.
func NewDiagnosticsUseCase(
	configStore port.ConfigStore,
	history port.HistoryStore,
	envChecker port.EnvChecker,
	logDir string,
	appVersion string,
) *DiagnosticsUseCase {
	return &DiagnosticsUseCase{
		configStore: configStore,
		history:     history,
		envChecker:  envChecker,
		logDir:      logDir,
		appVersion:  appVersion,
	}
}

// ExportDiagnosticZIP creates a redacted ZIP bundle at outPath.
func (u *DiagnosticsUseCase) ExportDiagnosticZIP(ctx context.Context, outPath string, anonymizePaths bool) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}

	var health domain.EnvHealth
	if u.envChecker != nil {
		health = u.envChecker.Check(ctx, cfg, u.appVersion)
	}

	var runs []domain.RunRecord
	if u.history != nil {
		runs, _ = u.history.QueryRuns(ctx, domain.RunFilter{Limit: 100})
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}

	f, err := os.Create(outPath)
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	zw := zip.NewWriter(f)

	sanitizer := newSanitizer(anonymizePaths)

	if healthBytes, err := json.MarshalIndent(health, "", "  "); err == nil {
		_ = writeZipEntry(zw, "env_health.json", sanitizer.clean(string(healthBytes)))
	}

	if rawCfg, err := os.ReadFile(u.configStore.ConfigPath()); err == nil {
		_ = writeZipEntry(zw, "config.toml", sanitizer.clean(string(rawCfg)))
	} else if cfgBytes, err := json.MarshalIndent(cfg, "", "  "); err == nil {
		_ = writeZipEntry(zw, "config.json", sanitizer.clean(string(cfgBytes)))
	}

	if runBytes, err := json.MarshalIndent(runs, "", "  "); err == nil {
		_ = writeZipEntry(zw, "recent_runs.json", sanitizer.clean(string(runBytes)))
	}

	if u.logDir != "" {
		if entries, err := os.ReadDir(u.logDir); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
					continue
				}
				if rawLog, err := os.ReadFile(filepath.Join(u.logDir, e.Name())); err == nil {
					_ = writeZipEntry(zw, filepath.ToSlash(filepath.Join("logs", e.Name())), sanitizer.clean(string(rawLog)))
				}
			}
		}
	}

	if err := zw.Close(); err != nil {
		_ = f.Close()
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	if err := f.Close(); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	return nil
}

func writeZipEntry(zw *zip.Writer, name, content string) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write([]byte(content))
	return err
}

type textSanitizer struct {
	anonymizePaths bool
	homeDir        string
	username       string
}

func newSanitizer(anonymizePaths bool) textSanitizer {
	s := textSanitizer{anonymizePaths: anonymizePaths}
	if anonymizePaths {
		s.homeDir, _ = os.UserHomeDir()
		if cur, err := user.Current(); err == nil {
			s.username = cur.Username
		}
	}
	return s
}

func (s textSanitizer) clean(input string) string {
	out := input
	for _, re := range secretRedactionPatterns {
		out = re.ReplaceAllStringFunc(out, func(match string) string {
			if idx := strings.IndexAny(match, ":="); idx > 0 {
				return match[:idx+1] + " [REDACTED]"
			}
			return "[REDACTED]"
		})
	}
	if s.anonymizePaths {
		if s.homeDir != "" {
			out = strings.ReplaceAll(out, s.homeDir, "<HOME>")
		}
		if s.username != "" {
			out = strings.ReplaceAll(out, s.username, "<USER>")
		}
	}
	return out
}
