package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/usecase"
)

type stubSecrets map[string]string

func (s stubSecrets) Get(_ context.Context, key string) (string, error) {
	v, ok := s[key]
	if !ok {
		return "", domain.NewCodedError(domain.ErrCodeSecretNotFound, map[string]any{"key": key})
	}
	return v, nil
}
func (s stubSecrets) Set(context.Context, string, string) error { return nil }
func (s stubSecrets) Delete(context.Context, string) error      { return nil }

type stubConfigStore struct {
	cfg  domain.AppConfig
	path string
}

func (s stubConfigStore) Load(context.Context) (domain.AppConfig, error) {
	return s.cfg, nil
}
func (stubConfigStore) Save(context.Context, domain.AppConfig) error { return nil }
func (s stubConfigStore) ConfigPath() string                         { return s.path }

type stubEnvChecker struct{ healthy bool }

func (c stubEnvChecker) Check(_ context.Context, _ domain.AppConfig, ver string) domain.EnvHealth {
	return domain.EnvHealth{Healthy: c.healthy, AppVersion: ver, OS: "linux", Arch: "amd64"}
}

type stubBackupEngine struct {
	backupCalls atomic.Int32
}

func (e *stubBackupEngine) Init(context.Context, port.RepoSpec, []string) error { return nil }
func (e *stubBackupEngine) Backup(context.Context, port.RepoSpec, domain.BackupRequest, func(domain.Progress)) (domain.BackupResult, error) {
	e.backupCalls.Add(1)
	return domain.BackupResult{SnapshotID: "abcdef12", FilesNew: 1}, nil
}
func (e *stubBackupEngine) Snapshots(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
	return nil, nil
}
func (e *stubBackupEngine) Forget(context.Context, port.RepoSpec, domain.ForgetRequest) (domain.ForgetResult, error) {
	return domain.ForgetResult{}, nil
}
func (e *stubBackupEngine) Prune(context.Context, port.RepoSpec, []string) error { return nil }
func (e *stubBackupEngine) Check(context.Context, port.RepoSpec, domain.CheckRequest) (domain.CheckResult, error) {
	return domain.CheckResult{Passed: true}, nil
}
func (e *stubBackupEngine) ListLocks(context.Context, port.RepoSpec, []string) ([]domain.LockInfo, error) {
	return nil, nil
}
func (e *stubBackupEngine) Unlock(context.Context, port.RepoSpec, []string) error { return nil }
func (e *stubBackupEngine) ListFiles(context.Context, port.RepoSpec, []string, string) ([]domain.FileEntry, error) {
	return nil, nil
}
func (e *stubBackupEngine) Diff(context.Context, port.RepoSpec, []string, string, string) ([]domain.DiffEntry, error) {
	return nil, nil
}
func (e *stubBackupEngine) Restore(context.Context, port.RepoSpec, domain.RestoreRequest, func(domain.Progress)) error {
	return nil
}
func (e *stubBackupEngine) Mount(context.Context, port.RepoSpec, []string, string) (func() error, error) {
	return func() error { return nil }, nil
}

func TestCLI_PasswordHelperPrintsExactSecretWithoutLogging(t *testing.T) {
	// Arrange
	var stdout, stderr bytes.Buffer
	app := &App{
		Secrets: stubSecrets{"kura:profile:work:local": "s3cr3t-pass"},
		Stdout:  &stdout,
		Stderr:  &stderr,
	}

	// Act
	code := app.Execute(context.Background(), []string{"password-helper", "--key", "kura:profile:work:local"})

	// Assert
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if stdout.String() != "s3cr3t-pass" {
		t.Fatalf("expected exact secret on stdout, got %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected zero stderr output, got %q", stderr.String())
	}
}

func TestCLI_CheckEnvJSONAndVersion(t *testing.T) {
	// Arrange
	var stdout, stderr bytes.Buffer
	app := &App{
		ConfigStore: stubConfigStore{},
		EnvChecker:  stubEnvChecker{healthy: true},
		Build:       BuildInfo{Version: "0.1.0", Commit: "abc1234", Date: "2026-12-05"},
		Stdout:      &stdout,
		Stderr:      &stderr,
	}

	// Act
	codeEnv := app.Execute(context.Background(), []string{"check-env", "--json"})
	var health domain.EnvHealth
	unmarshalErr := json.Unmarshal(stdout.Bytes(), &health)

	stdout.Reset()
	codeVer := app.Execute(context.Background(), []string{"version"})

	// Assert
	if codeEnv != 0 || unmarshalErr != nil || !health.Healthy || health.AppVersion != "0.1.0" {
		t.Fatalf("unexpected check-env result: code=%d err=%v health=%+v", codeEnv, unmarshalErr, health)
	}
	if codeVer != 0 || !bytes.Contains(stdout.Bytes(), []byte("kura 0.1.0")) {
		t.Fatalf("unexpected version output: code=%d out=%q", codeVer, stdout.String())
	}
}

func TestCLI_PasswordHelperRejectsInvalidAndUnregisteredKeys(t *testing.T) {
	// Arrange
	var stdout, stderr bytes.Buffer
	app := &App{
		ConfigStore: stubConfigStore{},
		Secrets:     stubSecrets{"kura:profile:work:local": "s3cr3t-pass"},
		Stdout:      &stdout,
		Stderr:      &stderr,
	}

	// Act
	codeInvalid := app.Execute(context.Background(), []string{"password-helper", "--key", "otherapp:secret"})
	codeUnregistered := app.Execute(context.Background(), []string{"password-helper", "--key", "kura:profile:work:local"})

	// Assert
	if codeInvalid != 2 {
		t.Fatalf("expected exit 2 for invalid key format, got %d", codeInvalid)
	}
	if codeUnregistered != 1 {
		t.Fatalf("expected exit 1 for unregistered key, got %d", codeUnregistered)
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected no secret leaked on stdout, got %q", stdout.String())
	}
}

func TestCLI_ParsesFlagsAndEnforcesIdempotencyAndProtectedDiagDir(t *testing.T) {
	// Arrange
	cfgDir := t.TempDir()
	dataDir := t.TempDir()
	srcDir := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "repo")
	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{
		config.NewLocalFirstProfile("work", "Work", []string{srcDir}, repoDir, "", ""),
	}
	cfgStore := stubConfigStore{cfg: cfg, path: filepath.Join(cfgDir, "config.toml")}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	eng := &stubBackupEngine{}
	backupUC := usecase.NewBackupUseCase(usecase.BackupDeps{
		ConfigStore: cfgStore,
		Registry:    reg,
		Engine:      eng,
	})
	diagUC := usecase.NewDiagnosticsUseCase(cfgStore, nil, stubEnvChecker{healthy: true}, "", "0.1.0")

	var stdout, stderr bytes.Buffer
	app := &App{
		Backup:      backupUC,
		Diagnostics: diagUC,
		ConfigStore: cfgStore,
		DataDir:     dataDir,
		Stdout:      &stdout,
		Stderr:      &stderr,
	}

	// Act
	codeBadTrigger := app.Execute(context.Background(), []string{"run", "--profile", "work", "--target", "local", "--trigger", "invalid"})
	codeBadMode := app.Execute(context.Background(), []string{"maintain", "--profile", "work", "--target", "local", "--mode", "destroy"})
	codeProtectedDiag := app.Execute(context.Background(), []string{"diag", "--out", filepath.Join(cfgDir, "diag.zip")})
	codeProtectedDataDiag := app.Execute(context.Background(), []string{"diag", "--out", filepath.Join(dataDir, "diag.zip")})
	codeIdem1 := app.Execute(context.Background(), []string{"run", "--profile", "work", "--target", "local", "--trigger", "manual", "--idempotency-key", "cli-key-1"})
	codeIdem2 := app.Execute(context.Background(), []string{"run", "--profile", "work", "--target", "local", "--trigger", "manual", "--idempotency-key", "cli-key-1"})

	// Assert
	if codeBadTrigger != 2 {
		t.Fatalf("expected exit 2 for invalid --trigger, got %d", codeBadTrigger)
	}
	if codeBadMode != 2 {
		t.Fatalf("expected exit 2 for invalid --mode, got %d", codeBadMode)
	}
	if codeProtectedDiag != 2 || codeProtectedDataDiag != 2 {
		t.Fatalf("expected exit 2 for diag --out in protected dirs, got cfg=%d data=%d", codeProtectedDiag, codeProtectedDataDiag)
	}
	if codeIdem1 != 0 || codeIdem2 != 0 || eng.backupCalls.Load() != 1 {
		t.Fatalf("expected CLI --idempotency-key deduplication, codes=%d/%d calls=%d", codeIdem1, codeIdem2, eng.backupCalls.Load())
	}
}

func TestCLI_PasswordHelperFallsBackToPrimaryTargetSecret(t *testing.T) {
	// Arrange
	var stdout, stderr bytes.Buffer
	cfg := domain.AppConfig{
		Profiles: []domain.Profile{
			{
				ID: "work",
				Targets: []domain.TargetConfig{
					{ID: "local", Primary: true, PasswordKeyringKey: "kura:profile:work:local"},
					{ID: "gdrive", Primary: false, PasswordKeyringKey: "kura:profile:work:gdrive"},
				},
			},
		},
	}
	app := &App{
		ConfigStore: stubConfigStore{cfg: cfg},
		Secrets:     stubSecrets{"kura:profile:work:local": "primary-s3cr3t"},
		Stdout:      &stdout,
		Stderr:      &stderr,
	}

	// Act
	code := app.Execute(context.Background(), []string{"password-helper", "--key", "kura:profile:work:gdrive"})

	// Assert
	if code != 0 {
		t.Fatalf("expected exit 0 via primary fallback, got %d", code)
	}
	if stdout.String() != "primary-s3cr3t" {
		t.Fatalf("expected primary secret on stdout, got %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected zero stderr output, got %q", stderr.String())
	}
}

type stubTranslator struct{}

func (stubTranslator) T(_ string, key string, _ map[string]any) string {
	return "translated:" + key
}

func (stubTranslator) AvailableLanguages() []string { return []string{"en", "ja"} }

func TestCLI_FormatErrorIncludesRedactedDetail(t *testing.T) {
	// Arrange
	app := &App{Translator: stubTranslator{}}
	err := domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{
		"detail": "upload failed token=ya29.secretToken999",
	})

	// Act
	formatted := app.formatError(context.Background(), err)

	// Assert
	if !strings.Contains(formatted, "translated:error.engine.failed") {
		t.Fatalf("expected translated summary, got %q", formatted)
	}
	if !strings.Contains(formatted, "detail: upload failed") || strings.Contains(formatted, "ya29.secretToken999") {
		t.Fatalf("expected redacted detail in formatted error, got %q", formatted)
	}
}
