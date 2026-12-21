package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/engine"
	"github.com/tai-kun/kura/internal/adapter/i18n"
	"github.com/tai-kun/kura/internal/adapter/platform"
	"github.com/tai-kun/kura/internal/adapter/store"
	"github.com/tai-kun/kura/internal/adapter/updater"
	"github.com/tai-kun/kura/internal/app/cli"
	wailsapp "github.com/tai-kun/kura/internal/app/wails"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/scanner"
	"github.com/tai-kun/kura/internal/core/usecase"
)

var (
	version          = "0.1.0"
	commit           = "dev"
	buildDate        = "unknown"
	releasePublicKey = ""
)

type tomlProfileCodec struct{}

func (tomlProfileCodec) MarshalProfile(p domain.Profile) ([]byte, error) {
	return store.MarshalProfileTOML(p)
}

func (tomlProfileCodec) UnmarshalProfile(data []byte) (domain.Profile, error) {
	return store.UnmarshalProfileTOML(data)
}

type activeGuards struct {
	backup  *usecase.BackupUseCase
	restore *usecase.RestoreUseCase
}

func (g activeGuards) ActiveJobCount() int   { return g.backup.ActiveJobCount() }
func (g activeGuards) ActiveMountCount() int { return len(g.restore.ListActiveMounts()) }

func init() {
	if commit != "dev" && buildDate != "unknown" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if commit == "dev" && len(s.Value) >= 7 {
					commit = s.Value[:7]
				}
			case "vcs.time":
				if buildDate == "unknown" && s.Value != "" {
					buildDate = s.Value
				}
			}
		}
	}
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	plat, err := platform.NewBundle()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize platform bundle: %v\n", err)
		return 1
	}

	// password-helper must never emit log output because restic reads stdout verbatim.
	isPasswordHelper := len(args) > 0 && args[0] == "password-helper"
	if isPasswordHelper {
		slog.SetDefault(slog.New(slog.DiscardHandler))
	} else {
		_ = os.MkdirAll(plat.Paths.StateDir, 0o700)
		logPath := filepath.Join(plat.Paths.StateDir, "kura.jsonl")
		if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil { //nolint:gosec // app-managed JSONL log in 0700 state dir
			defer func() { _ = lf.Close() }()
			slog.SetDefault(slog.New(domain.NewJSONLogHandler(lf, slog.LevelInfo)))
		} else {
			slog.SetDefault(slog.New(slog.DiscardHandler))
		}
	}

	configPath := filepath.Join(plat.Paths.ConfigDir, "config.toml")
	rcloneConfigPath := filepath.Join(plat.Paths.ConfigDir, "rclone.conf")
	historyPath := filepath.Join(plat.Paths.DataDir, "history.db")
	mountRoot := filepath.Join(plat.Paths.RuntimeDir, "mounts")

	configStore := store.NewTOMLConfigStore(configPath, version)
	historyStore, err := store.NewSQLiteHistoryStore(ctx, historyPath)
	if err != nil {
		slog.Error("failed to open history store", "event", "startup_error", "error", err)
		fmt.Fprintf(os.Stderr, "failed to open history store: %v\n", err)
		return 1
	}
	defer func() { _ = historyStore.Close() }()

	translator, err := i18n.NewEmbeddedTranslator()
	if err != nil {
		slog.Error("failed to load locale catalogs", "event", "startup_error", "error", err)
		fmt.Fprintf(os.Stderr, "failed to load locale catalogs: %v\n", err)
		return 1
	}

	cfg, _ := configStore.Load(ctx)
	binaryPath, err := os.Executable()
	if err != nil || binaryPath == "" {
		binaryPath = "kura"
	}

	resticEng := engine.NewResticEngine(cfg.Binaries.ResticPath)
	resticEng.SetRclonePath(cfg.Binaries.RclonePath)
	resticEng.SetRuntimeDir(plat.Paths.RuntimeDir)
	rcloneMirror := engine.NewRcloneMirror(cfg.Binaries.RclonePath)
	envChecker := engine.NewDefaultEnvChecker(rcloneConfigPath)
	registry := destination.NewRegistry(
		destination.NewLocalProvider(plat.MountChecker),
		destination.NewGDriveProvider(rcloneConfigPath),
	)
	eventBridge := &wailsapp.EventBridge{}

	backupUC := usecase.NewBackupUseCase(usecase.BackupDeps{
		ConfigStore:  configStore,
		History:      historyStore,
		Registry:     registry,
		Engine:       resticEng,
		Mirror:       rcloneMirror,
		Locker:       plat.ProcessLocker,
		Inspector:    plat.ProcessInspector,
		Notifier:     plat.Notifier,
		Translator:   translator,
		Locale:       plat.LocaleDetector,
		Events:       eventBridge,
		Scanner:      scanner.New(),
		BinaryPath:   binaryPath,
		RuntimeDir:   plat.Paths.RuntimeDir,
		ProfileCodec: tomlProfileCodec{},
	})

	restoreUC := usecase.NewRestoreUseCase(
		configStore,
		historyStore,
		registry,
		resticEng,
		eventBridge,
		binaryPath,
		mountRoot,
	)
	restoreUC.SetMirror(rcloneMirror)

	migrationUC := usecase.NewMigrationUseCase(
		configStore,
		plat.SecretStore,
		registry,
		resticEng,
		plat.Scheduler,
		tomlProfileCodec{},
		binaryPath,
	)

	diagnosticsUC := usecase.NewDiagnosticsUseCase(
		configStore,
		historyStore,
		envChecker,
		plat.Paths.StateDir,
		version,
	)

	// Headless CLI mode: never initialize Wails, GTK4, or WebView when subcommands are supplied.
	if len(args) > 0 {
		cliApp := &cli.App{
			Backup:      backupUC,
			Diagnostics: diagnosticsUC,
			ConfigStore: configStore,
			Secrets:     plat.SecretStore,
			EnvChecker:  envChecker,
			Translator:  translator,
			Locale:      plat.LocaleDetector,
			Build:       cli.BuildInfo{Version: version, Commit: commit, Date: buildDate},
			DataDir:     plat.Paths.DataDir,
			Stdout:      os.Stdout,
			Stderr:      os.Stderr,
		}
		return cliApp.Execute(ctx, args)
	}

	releaseSrc := updater.NewGitHubReleaseSource("tai-kun", "kura", releasePublicKey)
	updateUC := usecase.NewUpdateUseCase(
		configStore,
		historyStore,
		releaseSrc,
		plat.AppInstaller,
		plat.Scheduler,
		eventBridge,
		activeGuards{backup: backupUC, restore: restoreUC},
		version,
		binaryPath,
	)
	updateUC.SetUpgradeDir(plat.Paths.UpgradeDir())
	updateUC.SetOnRestart(eventBridge.Quit)

	_ = updateUC.RunPostUpgradeHook(ctx)

	backupSvc := wailsapp.NewBackupService(backupUC, historyStore)
	backupSvc.SetAppContext(ctx)
	restoreSvc := wailsapp.NewRestoreService(restoreUC)
	restoreSvc.SetAppContext(ctx)

	profileSvc := wailsapp.NewProfileService(configStore, registry, plat.Scheduler, backupUC, migrationUC, plat.SecretStore, resticEng, binaryPath)
	profileSvc.SetOnProfileMutated(func(profileID string) {
		restoreSvc.InvalidateSnapshots(profileID, "")
	})
	backupSvc.SetOnSnapshotsChanged(func(profileID, targetID string) {
		restoreSvc.InvalidateSnapshots(profileID, targetID)
	})

	services := wailsapp.Services{
		Profile: profileSvc,
		Backup:  backupSvc,
		Restore: restoreSvc,
		System: func() *wailsapp.SystemService {
			s := wailsapp.NewSystemService(configStore, registry, envChecker, migrationUC, diagnosticsUC, translator, plat.LocaleDetector, rcloneConfigPath, version)
			s.SetDataDir(plat.Paths.DataDir)
			return s
		}(),
		Update: wailsapp.NewUpdateService(updateUC),
	}

	distFS, err := loadFrontendAssets()
	if err != nil {
		slog.Error("failed to load embedded frontend assets", "event", "startup_error", "error", err)
		fmt.Fprintf(os.Stderr, "failed to load embedded frontend assets: %v\n", err)
		return 1
	}

	_ = backupUC.ReconcileStaleRunningRuns(ctx)

	if err := wailsapp.RunGUI(ctx, distFS, services, eventBridge, func(startupCtx context.Context) {
		go backupUC.WatchExternalRuns(startupCtx, time.Second)
		_, _ = updateUC.CheckUpdateOnStartup(startupCtx)
	}, func() {
		backupUC.WaitActiveRuns(5 * time.Second)
		_ = restoreUC.UnmountAll()
	}); err != nil {
		slog.Error("GUI exited with error", "event", "gui_error", "error", err)
		fmt.Fprintf(os.Stderr, "GUI exited with error: %v\n", err)
		return 1
	}
	return 0
}
