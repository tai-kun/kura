package wailsapp

import (
	"context"
	"testing"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/i18n"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
)

type memConfig struct {
	cfg domain.AppConfig
}

func (m *memConfig) Load(context.Context) (domain.AppConfig, error) { return m.cfg, nil }
func (m *memConfig) Save(_ context.Context, cfg domain.AppConfig) error {
	m.cfg = cfg
	return nil
}
func (m *memConfig) ConfigPath() string { return "" }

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
	saved, saveErr := svc.SaveProfile(ctx, validProfile, "top-secret", false)
	listed, listErr := svc.ListProfiles(ctx)
	delErr := svc.DeleteProfile(ctx, "work")
	afterDel, _ := svc.ListProfiles(ctx)

	// Assert
	if domain.ErrorCode(invalidErr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config error, got %v", invalidErr)
	}
	if saveErr != nil || listErr != nil || delErr != nil {
		t.Fatalf("unexpected errors: save=%v list=%v del=%v", saveErr, listErr, delErr)
	}
	if saved.ID != "work" || len(listed) != 1 || len(afterDel) != 0 {
		t.Fatalf("unexpected profile lifecycle: saved=%s listed=%d afterDel=%d", saved.ID, len(listed), len(afterDel))
	}
	if secrets["kura:profile:work:local"] != "top-secret" {
		t.Fatalf("expected initial password stored in keyring")
	}
}

func TestSystemService_GetTranslationsAutoResolvesLocale(t *testing.T) {
	// Arrange
	tr, err := i18n.NewEmbeddedTranslator()
	if err != nil {
		t.Fatalf("NewEmbeddedTranslator: %v", err)
	}
	svc := NewSystemService(&memConfig{}, nil, nil, nil, tr, stubLocale("ja"), "", "0.1.0")

	// Act
	jaCatalog := svc.GetTranslations(context.Background(), "auto")
	enCatalog := svc.GetTranslations(context.Background(), "en")

	// Assert
	if jaCatalog["nav.dashboard"] != "ダッシュボード" {
		t.Fatalf("expected Japanese auto catalog, got %q", jaCatalog["nav.dashboard"])
	}
	if enCatalog["nav.dashboard"] != "Dashboard" {
		t.Fatalf("expected English catalog, got %q", enCatalog["nav.dashboard"])
	}
}
