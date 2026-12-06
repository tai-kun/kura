package wailsapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/i18n"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
)

type memConfig struct {
	cfg     domain.AppConfig
	path    string
	saveErr error
}

func (m *memConfig) Load(context.Context) (domain.AppConfig, error) { return m.cfg, nil }
func (m *memConfig) Save(_ context.Context, cfg domain.AppConfig) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	m.cfg = cfg
	return nil
}
func (m *memConfig) ConfigPath() string { return m.path }

type memSecrets map[string]string

func (m memSecrets) Get(_ context.Context, k string) (string, error) { return m[k], nil }
func (m memSecrets) Set(_ context.Context, k, v string) error        { m[k] = v; return nil }
func (m memSecrets) Delete(_ context.Context, k string) error        { delete(m, k); return nil }

type stubLocale string

func (l stubLocale) Detect(context.Context) string { return string(l) }

func TestProfileService_SaveListDeleteAndRejectInvalid(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.1.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	ctx := context.Background()

	validProfile := config.NewLocalFirstProfile("work", "Work", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	invalidProfile := domain.Profile{ID: "", Name: "Broken"}

	// Act
	_, invalidErr := svc.SaveProfile(ctx, invalidProfile, "", false)
	_, shortPwErr := svc.SaveProfile(ctx, validProfile, "short", true)
	saved, saveErr := svc.SaveProfile(ctx, validProfile, "top-secret-password-123", false)
	storedAfterSave := secrets["kura:profile:work:local"]
	listed, listErr := svc.ListProfiles(ctx)
	delErr := svc.DeleteProfile(ctx, "work")
	afterDel, _ := svc.ListProfiles(ctx)
	_, stillInKeyring := secrets["kura:profile:work:local"]

	// Assert
	if domain.ErrorCode(invalidErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config error, got %v", invalidErr)
	}
	if domain.ErrorCode(shortPwErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config error for short password, got %v", shortPwErr)
	}
	if saveErr != nil || listErr != nil || delErr != nil {
		t.Fatalf("unexpected errors: save=%v list=%v del=%v", saveErr, listErr, delErr)
	}
	if saved.ID != "work" || len(listed) != 1 || len(afterDel) != 0 {
		t.Fatalf("unexpected profile lifecycle: saved=%s listed=%d afterDel=%d", saved.ID, len(listed), len(afterDel))
	}
	if storedAfterSave != "top-secret-password-123" {
		t.Fatalf("expected initial password stored in keyring")
	}
	if stillInKeyring {
		t.Fatalf("expected keyring secret deleted on DeleteProfile")
	}
}

func TestSystemService_GetTranslationsAutoResolvesLocale(t *testing.T) {
	// Arrange
	tr, err := i18n.NewEmbeddedTranslator()
	if err != nil {
		t.Fatalf("NewEmbeddedTranslator: %v", err)
	}
	svc := NewSystemService(&memConfig{}, nil, nil, nil, nil, tr, stubLocale("ja"), "", "0.1.0")

	// Act
	jaCatalog := svc.GetTranslations(context.Background(), "auto")
	enCatalog := svc.GetTranslations(context.Background(), "en")

	// Assert
	if jaCatalog["nav.dashboard"] != "ホーム" {
		t.Fatalf("expected Japanese auto catalog, got %q", jaCatalog["nav.dashboard"])
	}
	if enCatalog["nav.dashboard"] != "Dashboard" {
		t.Fatalf("expected English catalog, got %q", enCatalog["nav.dashboard"])
	}
}

func TestSystemService_SaveSettingsBlocksBinaryPathModification(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.1.0")}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewSystemService(cfgStore, reg, nil, nil, nil, nil, nil, "", "0.1.0")
	mutated := config.DefaultAppConfig("0.1.0")
	mutated.Binaries.RclonePath = "/tmp/evil-rclone"

	// Act
	err := svc.SaveSettings(context.Background(), mutated)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected SaveSettings to reject binary path change via IPC, got %v", err)
	}
}

func TestSystemService_ExportDiagnosticZipRejectsUnsafePaths(t *testing.T) {
	// Arrange
	cfgDir := t.TempDir()
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.1.0"), path: filepath.Join(cfgDir, "config.toml")}
	svc := NewSystemService(cfgStore, nil, nil, nil, nil, nil, nil, "", "0.1.0")

	// Act
	errNonZip := svc.ExportDiagnosticZip(context.Background(), "/tmp/bashrc", true)
	errRelative := svc.ExportDiagnosticZip(context.Background(), "diag.zip", true)
	errInCfgDir := svc.ExportDiagnosticZip(context.Background(), filepath.Join(cfgDir, "diag.zip"), true)

	// Assert
	if domain.ErrorCode(errNonZip) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for non-.zip path, got %v", errNonZip)
	}
	if domain.ErrorCode(errRelative) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for relative path, got %v", errRelative)
	}
	if domain.ErrorCode(errInCfgDir) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for path inside config dir, got %v", errInCfgDir)
	}
}

func TestSystemService_SaveSettingsPreservesProfilesAndProtectsDataDir(t *testing.T) {
	// Arrange
	baseCfg := config.DefaultAppConfig("0.1.0")
	baseCfg.Profiles = []domain.Profile{
		config.NewLocalFirstProfile("work", "Work", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target"),
	}
	cfgDir := t.TempDir()
	dataDir := t.TempDir()
	cfgStore := &memConfig{cfg: baseCfg, path: filepath.Join(cfgDir, "config.toml")}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewSystemService(cfgStore, reg, nil, nil, nil, nil, nil, "", "0.1.0")
	svc.SetDataDir(dataDir)

	mutated := baseCfg
	mutated.Profiles = nil
	mutated.General.Language = "ja"

	// Act
	saveErr := svc.SaveSettings(context.Background(), mutated)
	dataDirErr := svc.ExportDiagnosticZip(context.Background(), filepath.Join(dataDir, "diag.zip"), true)
	resolvedTilde, tildeErr := validateDiagnosticZipPath("~/kura-diag.zip", cfgStore.path, dataDir)

	// Assert
	if saveErr != nil {
		t.Fatalf("SaveSettings failed: %v", saveErr)
	}
	if len(cfgStore.cfg.Profiles) != 1 || cfgStore.cfg.Profiles[0].ID != "work" {
		t.Fatalf("expected SaveSettings to preserve existing profiles, got %+v", cfgStore.cfg.Profiles)
	}
	if domain.ErrorCode(dataDirErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for diagnostic output in dataDir, got %v", dataDirErr)
	}
	if tildeErr != nil || !filepath.IsAbs(resolvedTilde) {
		t.Fatalf("expected ~/kura-diag.zip to expand to absolute path, got %q err=%v", resolvedTilde, tildeErr)
	}
}

func TestNormalizeRunOutcome_DoesNotFailRPCOnWarningOrSkipped(t *testing.T) {
	// Arrange
	warnRec := domain.RunRecord{
		Status:      domain.RunStatusWarning,
		ErrorCode:   domain.ErrCodeLockTooFresh,
		ErrorParams: map[string]any{"age_minutes": 4, "threshold_minutes": 30},
	}
	warnErr := domain.NewCodedError(domain.ErrCodeLockTooFresh, warnRec.ErrorParams)
	failRec := domain.RunRecord{Status: domain.RunStatusFailed, ErrorCode: domain.ErrCodeEngineFailed}
	failErr := domain.NewCodedError(domain.ErrCodeEngineFailed, nil)

	// Act
	gotWarnRec, gotWarnErr := normalizeRunOutcome(warnRec, warnErr)
	gotFailRec, gotFailErr := normalizeRunOutcome(failRec, failErr)

	// Assert
	if gotWarnErr != nil {
		t.Fatalf("expected warning run to resolve without RPC error, got %v", gotWarnErr)
	}
	if gotWarnRec.Status != domain.RunStatusWarning || gotWarnRec.ErrorCode != domain.ErrCodeLockTooFresh {
		t.Fatalf("expected warning metadata preserved, got %+v", gotWarnRec)
	}
	if gotFailErr == nil || gotFailRec.Status != domain.RunStatusFailed {
		t.Fatalf("expected failed run to still return error, got rec=%+v err=%v", gotFailRec, gotFailErr)
	}
}

func TestSystemService_StartGDriveOAuthCancelsPreviousRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake rclone test runs on Unix")
	}

	// Arrange
	dir := t.TempDir()
	startedFlag := filepath.Join(dir, "first-started")
	fakeRclone := filepath.Join(dir, "fake-rclone.sh")
	script := "#!/bin/sh\nif [ ! -f \"" + startedFlag + "\" ]; then\n  touch \"" + startedFlag + "\"\n  sleep 30\n  exit 0\nfi\nprintf -- '--->\\n{\"access_token\":\"tok-second\"}\\n<---\\n'\n"
	if err := os.WriteFile(fakeRclone, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake rclone: %v", err)
	}
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Binaries.RclonePath = fakeRclone
	cfgStore := &memConfig{cfg: cfg, path: filepath.Join(dir, "config.toml")}
	rcloneCfg := filepath.Join(dir, "rclone.conf")
	svc := NewSystemService(cfgStore, nil, nil, nil, nil, nil, nil, rcloneCfg, "0.3.0")

	firstErrCh := make(chan error, 1)
	go func() {
		firstErrCh <- svc.StartGDriveOAuth(context.Background(), "kura-gdrive", "", "")
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(startedFlag); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first StartGDriveOAuth did not start in time")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Act
	secondErr := svc.StartGDriveOAuth(context.Background(), "kura-gdrive", "", "")
	firstErr := <-firstErrCh

	// Assert
	if secondErr != nil {
		t.Fatalf("second StartGDriveOAuth failed: %v", secondErr)
	}
	if firstErr == nil {
		t.Fatal("expected first StartGDriveOAuth to be canceled")
	}
	rawConf, err := os.ReadFile(rcloneCfg)
	if err != nil {
		t.Fatalf("read rclone.conf: %v", err)
	}
	if !strings.Contains(string(rawConf), `"access_token":"tok-second"`) {
		t.Fatalf("expected second token in rclone.conf, got:\n%s", rawConf)
	}
}

func TestProfileService_SaveProfileSeedsSecondaryTargetPassword(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.3.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	ctx := context.Background()

	profile := config.NewLocalFirstProfile("work", "Work", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	if _, err := svc.SaveProfile(ctx, profile, "top-secret-password-123", false); err != nil {
		t.Fatalf("initial SaveProfile: %v", err)
	}

	secondary := profile.Targets[0]
	secondary.ID = "local-2"
	secondary.Primary = false
	secondary.PasswordKeyringKey = "kura:profile:work:local-2"
	secondary.Options = map[string]any{"repo_path": "/mnt/hdd/repo-2"}
	profile.Targets = append(profile.Targets, secondary)

	// Act
	if _, err := svc.SaveProfile(ctx, profile, "", false); err != nil {
		t.Fatalf("secondary SaveProfile: %v", err)
	}

	// Assert
	if secrets["kura:profile:work:local-2"] != "top-secret-password-123" {
		t.Fatalf("expected secondary target password seeded from primary, got %q", secrets["kura:profile:work:local-2"])
	}
}

func TestProfileService_SaveProfileRollsBackSeededSecondaryPasswordOnSaveError(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.3.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	ctx := context.Background()

	profile := config.NewLocalFirstProfile("work", "Work", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	if _, err := svc.SaveProfile(ctx, profile, "top-secret-password-123", false); err != nil {
		t.Fatalf("initial SaveProfile: %v", err)
	}

	secondary := profile.Targets[0]
	secondary.ID = "local-2"
	secondary.Primary = false
	secondary.PasswordKeyringKey = "kura:profile:work:local-2"
	secondary.Options = map[string]any{"repo_path": "/mnt/hdd/repo-2"}
	profile.Targets = append(profile.Targets, secondary)
	cfgStore.saveErr = errors.New("disk full")

	// Act
	_, err := svc.SaveProfile(ctx, profile, "", false)

	// Assert
	if err == nil {
		t.Fatal("expected SaveProfile to fail when configStore.Save fails")
	}
	if _, exists := secrets["kura:profile:work:local-2"]; exists {
		t.Fatalf("expected seeded secondary secret to be rolled back on save error")
	}
	if secrets["kura:profile:work:local"] != "top-secret-password-123" {
		t.Fatalf("expected primary secret to remain intact")
	}
}
