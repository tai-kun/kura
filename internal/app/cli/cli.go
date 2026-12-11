package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/usecase"
)

// BuildInfo carries compile-time release metadata for `kura version`.
type BuildInfo struct {
	Version string
	Commit  string
	Date    string
}

// App wires headless CLI subcommands without initializing any GUI or display server.
type App struct {
	Backup      *usecase.BackupUseCase
	Diagnostics *usecase.DiagnosticsUseCase
	ConfigStore port.ConfigStore
	Secrets     port.SecretStore
	EnvChecker  port.EnvChecker
	Translator  port.Translator
	Locale      port.LocaleDetector
	DataDir     string
	Build       BuildInfo
	Stdout      io.Writer
	Stderr      io.Writer
}

// Execute dispatches a CLI subcommand and returns an OS exit code.
func (a *App) Execute(ctx context.Context, args []string) int {
	if len(args) == 0 {
		a.printUsage()
		return 2
	}

	switch args[0] {
	case "run":
		return a.runBackup(ctx, args[1:])
	case "maintain":
		return a.runMaintain(ctx, args[1:])
	case "password-helper":
		return a.runPasswordHelper(ctx, args[1:])
	case "diag":
		return a.runDiag(ctx, args[1:])
	case "check-env":
		return a.runCheckEnv(ctx, args[1:])
	case "version", "--version", "-v":
		return a.runVersion()
	case "help", "--help", "-h":
		a.printUsage()
		return 0
	default:
		_, _ = fmt.Fprintf(a.Stderr, "unknown command: %s\n", args[0])
		a.printUsage()
		return 2
	}
}

func (a *App) runBackup(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	profileID := fs.String("profile", "", "profile ID")
	targetID := fs.String("target", "", "target ID")
	trigger := fs.String("trigger", string(domain.TriggerSchedule), "trigger source (manual|schedule)")
	idemKey := fs.String("idempotency-key", "", "optional idempotency key")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	pID, err := domain.ParseProfileID(*profileID)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 2
	}
	tID, err := domain.ParseTargetID(*targetID)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 2
	}
	parsedTrigger, err := domain.ParseTriggerSource(*trigger)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 2
	}

	slog.Info("cli backup started",
		"event", "cli_run_start",
		"profile_id", pID.String(),
		"target_id", tID.String(),
		"trigger", string(parsedTrigger.Value()),
	)

	var rec domain.RunRecord
	if strings.TrimSpace(*idemKey) != "" {
		parsedKey, keyErr := domain.ParseIdempotencyKey(*idemKey)
		if keyErr != nil {
			slog.Error("cli backup invalid idempotency key",
				"event", "cli_run_error",
				"profile_id", pID.String(),
				"target_id", tID.String(),
				"error_code", domain.ErrorCode(keyErr),
				"error", keyErr,
			)
			_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, keyErr))
			return 2
		}
		rec, err = a.Backup.RunBackupWithKey(ctx, pID.String(), tID.String(), parsedTrigger.Value(), parsedKey.String())
	} else {
		rec, err = a.Backup.RunBackup(ctx, pID.String(), tID.String(), parsedTrigger.Value())
	}
	if err != nil {
		if rec.Status == domain.RunStatusSkipped {
			slog.Warn("cli backup skipped",
				"event", "cli_run_skipped",
				"profile_id", pID.String(),
				"target_id", tID.String(),
				"error_code", domain.ErrorCode(err),
				"error", err,
			)
			_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
			return 0
		}
		slog.Error("cli backup failed",
			"event", "cli_run_error",
			"profile_id", pID.String(),
			"target_id", tID.String(),
			"error_code", domain.ErrorCode(err),
			"error", err,
		)
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 1
	}

	slog.Info("cli backup completed",
		"event", "cli_run_complete",
		"profile_id", pID.String(),
		"target_id", tID.String(),
		"status", string(rec.Status),
		"snapshot_id", rec.SnapshotID,
	)
	_, _ = fmt.Fprintf(a.Stdout, "backup %s: snapshot=%s new=%d changed=%d bytes_added=%d\n",
		rec.Status, rec.SnapshotID, rec.FilesNew, rec.FilesChanged, rec.BytesAdded)
	return 0
}

func (a *App) runMaintain(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("maintain", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	profileID := fs.String("profile", "", "profile ID")
	targetID := fs.String("target", "", "target ID")
	mode := fs.String("mode", "", "maintenance mode (prune|check)")
	trigger := fs.String("trigger", string(domain.TriggerSchedule), "trigger source (manual|schedule)")
	idemKey := fs.String("idempotency-key", "", "optional idempotency key")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	pID, err := domain.ParseProfileID(*profileID)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 2
	}
	tID, err := domain.ParseTargetID(*targetID)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 2
	}
	parsedMode, err := domain.ParseMaintenanceMode(*mode)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 2
	}
	parsedTrigger, err := domain.ParseTriggerSource(*trigger)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 2
	}

	slog.Info("cli maintenance started",
		"event", "cli_maintain_start",
		"profile_id", pID.String(),
		"target_id", tID.String(),
		"mode", parsedMode.String(),
		"trigger", string(parsedTrigger.Value()),
	)

	var rec domain.RunRecord
	if strings.TrimSpace(*idemKey) != "" {
		parsedKey, keyErr := domain.ParseIdempotencyKey(*idemKey)
		if keyErr != nil {
			slog.Error("cli maintenance invalid idempotency key",
				"event", "cli_maintain_error",
				"profile_id", pID.String(),
				"target_id", tID.String(),
				"mode", parsedMode.String(),
				"error_code", domain.ErrorCode(keyErr),
				"error", keyErr,
			)
			_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, keyErr))
			return 2
		}
		rec, err = a.Backup.RunMaintenanceWithKey(ctx, pID.String(), tID.String(), parsedMode.String(), parsedTrigger.Value(), parsedKey.String())
	} else {
		rec, err = a.Backup.RunMaintenance(ctx, pID.String(), tID.String(), parsedMode.String(), parsedTrigger.Value())
	}
	if err != nil {
		if rec.Status == domain.RunStatusSkipped {
			slog.Warn("cli maintenance skipped",
				"event", "cli_maintain_skipped",
				"profile_id", pID.String(),
				"target_id", tID.String(),
				"mode", parsedMode.String(),
				"error_code", domain.ErrorCode(err),
				"error", err,
			)
			_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
			return 0
		}
		slog.Error("cli maintenance failed",
			"event", "cli_maintain_error",
			"profile_id", pID.String(),
			"target_id", tID.String(),
			"mode", parsedMode.String(),
			"error_code", domain.ErrorCode(err),
			"error", err,
		)
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 1
	}

	slog.Info("cli maintenance completed",
		"event", "cli_maintain_complete",
		"profile_id", pID.String(),
		"target_id", tID.String(),
		"mode", parsedMode.String(),
		"status", string(rec.Status),
	)
	_, _ = fmt.Fprintf(a.Stdout, "maintain (%s) %s\n", parsedMode.String(), rec.Status)
	return 0
}

func (a *App) runPasswordHelper(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("password-helper", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	key := fs.String("key", "", "keyring key")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	parsedKey, err := domain.ParseKeyringKey(*key)
	if err != nil {
		return 2
	}
	var cfg domain.AppConfig
	if a.ConfigStore != nil {
		var loadErr error
		cfg, loadErr = a.ConfigStore.Load(ctx)
		if loadErr != nil {
			return 1
		}
		if !isKeyRegisteredInConfig(cfg, parsedKey.String()) {
			return 1
		}
	}
	// Never log anything in password-helper; restic reads stdout verbatim as the repository password.
	secret, err := a.Secrets.Get(ctx, parsedKey.String())
	if err != nil || secret == "" {
		if primaryKey := findPrimaryKeyForSecondaryKey(cfg, parsedKey.String()); primaryKey != "" {
			secret, err = a.Secrets.Get(ctx, primaryKey)
		}
	}
	if err != nil || secret == "" {
		return 1
	}
	secretBytes := []byte(secret)
	defer clear(secretBytes)
	_, _ = a.Stdout.Write(secretBytes)
	return 0
}

func isKeyRegisteredInConfig(cfg domain.AppConfig, key string) bool {
	for _, p := range cfg.Profiles {
		for _, t := range p.Targets {
			if t.PasswordKeyringKey == key {
				return true
			}
		}
	}
	return false
}

func findPrimaryKeyForSecondaryKey(cfg domain.AppConfig, key string) string {
	for _, p := range cfg.Profiles {
		matchedSecondary := false
		primaryKey := ""
		for _, t := range p.Targets {
			if t.Primary && t.PasswordKeyringKey != "" {
				primaryKey = t.PasswordKeyringKey
			}
			if !t.Primary && t.PasswordKeyringKey == key {
				matchedSecondary = true
			}
		}
		if matchedSecondary && primaryKey != "" && primaryKey != key {
			return primaryKey
		}
	}
	return ""
}

func (a *App) runDiag(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("diag", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	outPath := fs.String("out", "", "output ZIP path")
	anonymize := fs.Bool("anonymize-paths", false, "anonymize usernames and local paths")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	var protected []string
	if a.ConfigStore != nil {
		if cfgPath := strings.TrimSpace(a.ConfigStore.ConfigPath()); cfgPath != "" {
			protected = append(protected, filepath.Dir(cfgPath))
		}
	}
	if strings.TrimSpace(a.DataDir) != "" {
		protected = append(protected, a.DataDir)
	}
	safeOut, err := domain.ParseSafeDiagnosticZipPath(*outPath, protected...)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 2
	}

	slog.Info("cli diagnostics export started",
		"event", "cli_diag_start",
		"anonymize_paths", *anonymize,
	)
	if err := a.Diagnostics.ExportDiagnosticZIP(ctx, safeOut.String(), *anonymize); err != nil {
		slog.Error("cli diagnostics export failed",
			"event", "cli_diag_error",
			"error_code", domain.ErrorCode(err),
			"error", err,
		)
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 1
	}
	slog.Info("cli diagnostics export completed",
		"event", "cli_diag_complete",
		"anonymize_paths", *anonymize,
	)
	_, _ = fmt.Fprintf(a.Stdout, "diagnostic bundle written to %s\n", safeOut.String())
	return 0
}

func (a *App) runCheckEnv(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("check-env", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := a.ConfigStore.Load(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(a.Stderr, a.formatError(ctx, err))
		return 1
	}
	health := a.EnvChecker.Check(ctx, cfg, a.Build.Version)
	if *asJSON {
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(health)
	} else {
		_, _ = fmt.Fprintf(a.Stdout, "Kura %s (%s/%s)\n", health.AppVersion, health.OS, health.Arch)
		_, _ = fmt.Fprintf(a.Stdout, "  restic:    available=%v (%s)\n", health.Restic.Available, health.Restic.Version)
		_, _ = fmt.Fprintf(a.Stdout, "  rclone:    available=%v (%s, go=%s, pq-tls=%v)\n",
			health.Rclone.Available, health.Rclone.Version, health.Rclone.GoVersion, health.Rclone.PQTLSReady)
		_, _ = fmt.Fprintf(a.Stdout, "  fuse:      supported=%v available=%v (%s)\n",
			health.Fuse.Supported, health.Fuse.Available, health.Fuse.Binary)
		_, _ = fmt.Fprintf(a.Stdout, "  scheduler: ok=%v (%s)\n", health.SchedulerOK, health.SchedulerNote)
	}
	if !health.Healthy {
		return 1
	}
	return 0
}

func (a *App) runVersion() int {
	_, _ = fmt.Fprintf(a.Stdout, "kura %s (commit=%s built=%s)\n", a.Build.Version, a.Build.Commit, a.Build.Date)
	return 0
}

func (a *App) formatError(ctx context.Context, err error) string {
	code := domain.ErrorCode(err)
	detail := domain.ErrorDetail(err)
	if code == "" || a.Translator == nil {
		if code != "" && detail != "" {
			return fmt.Sprintf("%s\ndetail: %s", code, detail)
		}
		return domain.RedactSecrets(err.Error())
	}
	lang := "en"
	if a.Locale != nil {
		if detected := a.Locale.Detect(ctx); detected != "" {
			lang = detected
		}
	}
	summary := a.Translator.T(lang, code, domain.RedactErrorParams(domain.ErrorParams(err)))
	if detail != "" && !strings.Contains(summary, detail) {
		return fmt.Sprintf("%s\ndetail: %s", summary, detail)
	}
	return summary
}

func (a *App) printUsage() {
	_, _ = fmt.Fprintln(a.Stderr, "Usage: kura <run|maintain|password-helper|diag|check-env|version> [flags]")
}
