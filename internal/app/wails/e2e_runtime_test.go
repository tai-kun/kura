package wailsapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/i18n"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

type e2eMemConfig struct {
	cfg  domain.AppConfig
	path string
}

func (m *e2eMemConfig) Load(context.Context) (domain.AppConfig, error) { return m.cfg, nil }
func (m *e2eMemConfig) Save(_ context.Context, cfg domain.AppConfig) error {
	m.cfg = cfg
	return nil
}
func (m *e2eMemConfig) ConfigPath() string { return m.path }

type e2eMemSecrets map[string]string

func (m e2eMemSecrets) Get(_ context.Context, k string) (string, error) { return m[k], nil }
func (m e2eMemSecrets) Set(_ context.Context, k, v string) error        { m[k] = v; return nil }
func (m e2eMemSecrets) Delete(_ context.Context, k string) error        { delete(m, k); return nil }

type e2eStubLocale string

func (l e2eStubLocale) Detect(context.Context) string { return string(l) }

type stubEnvChecker struct{}

func (stubEnvChecker) Check(_ context.Context, _ domain.AppConfig, appVersion string) domain.EnvHealth {
	return domain.EnvHealth{
		Healthy:    true,
		OS:         "linux",
		Arch:       "amd64",
		AppVersion: appVersion,
	}
}

var _ port.EnvChecker = stubEnvChecker{}

func TestSecurityHeadersMiddlewareAllowsSelfRuntime(t *testing.T) {
	handler := SecurityHeadersMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/wails/runtime.js", nil))

	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "connect-src 'self'") {
		t.Fatalf("CSP must allow self-hosted /wails/runtime.js and /wails/runtime RPC, got %q", csp)
	}
}

func TestMarshalWailsErrorSerializesCodedError(t *testing.T) {
	err := domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "repo_path"})
	raw := MarshalWailsError(err)
	if len(raw) == 0 {
		t.Fatal("expected CodedError to marshal as JSON")
	}
	var decoded struct {
		Code   string         `json:"code"`
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal marshaled error: %v", err)
	}
	if decoded.Code != domain.ErrCodeInvalidConfig || decoded.Params["field"] != "repo_path" {
		t.Fatalf("unexpected decoded error: %+v", decoded)
	}
}

func TestSystemServiceHealthCheckPropagatesReleaseVersionAndPresets(t *testing.T) {
	translator, err := i18n.NewEmbeddedTranslator()
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	cfgStore := &e2eMemConfig{
		cfg:  config.DefaultAppConfig("1.2.3"),
		path: filepath.Join(t.TempDir(), "config.toml"),
	}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	sys := NewSystemService(cfgStore, reg, stubEnvChecker{}, nil, nil, translator, e2eStubLocale("ja"), "", "1.2.3")

	health, err := sys.HealthCheck(context.Background())
	if err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	if health.AppVersion != "1.2.3" {
		t.Fatalf("AppVersion = %q, want 1.2.3", health.AppVersion)
	}

	presets := sys.GetPresetFolders(context.Background())
	if len(presets) < 5 {
		t.Fatalf("expected at least 5 preset folders, got %d", len(presets))
	}
}

func TestProfileServiceSaveAndListProfileRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := &e2eMemConfig{
		cfg:  config.DefaultAppConfig("1.2.3"),
		path: filepath.Join(tmp, "config.toml"),
	}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	secrets := e2eMemSecrets{}
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "/usr/bin/kura")

	profile := config.NewLocalFirstProfile(
		"e2e-personal",
		"大切なファイル",
		[]string{filepath.Join(tmp, "docs")},
		filepath.Join(tmp, "repo"),
		"",
		"",
	)

	saved, err := svc.SaveProfile(context.Background(), profile, "strong-e2e-passphrase-2026", false)
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	if saved.ID != profile.ID {
		t.Fatalf("saved.ID = %q, want %q", saved.ID, profile.ID)
	}
	list, err := svc.ListProfiles(context.Background())
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if len(list) != 1 || list[0].Name != "大切なファイル" {
		t.Fatalf("unexpected persisted profiles: %+v", list)
	}
}

func TestMarshalWailsErrorSerializesPlainAndRedactsSecrets(t *testing.T) {
	// Arrange
	plainErr := errors.New("rclone failed: client_secret=topSecret123 ya29.oauthLeak")
	codedErr := domain.WrapCodedError(domain.ErrCodeEngineFailed, errors.New("cause token=1//refreshLeak"), map[string]any{
		"detail": "stderr Bearer ya29.codedLeak",
	})

	// Act
	rawPlain := MarshalWailsError(plainErr)
	rawCoded := MarshalWailsError(codedErr)

	// Assert
	var decodedPlain, decodedCoded struct {
		Code   string         `json:"code"`
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal(rawPlain, &decodedPlain); err != nil {
		t.Fatalf("unmarshal plain error: %v", err)
	}
	if decodedPlain.Code != domain.ErrCodeEngineFailed {
		t.Fatalf("expected error.engine.failed for plain error, got %q", decodedPlain.Code)
	}
	if detail, _ := decodedPlain.Params["detail"].(string); detail == "" || strings.Contains(detail, "topSecret123") || strings.Contains(detail, "ya29.oauthLeak") {
		t.Fatalf("expected redacted detail for plain error, got %q", detail)
	}
	if err := json.Unmarshal(rawCoded, &decodedCoded); err != nil {
		t.Fatalf("unmarshal coded error: %v", err)
	}
	if detail, _ := decodedCoded.Params["detail"].(string); strings.Contains(detail, "ya29.codedLeak") || !strings.Contains(detail, "[REDACTED]") {
		t.Fatalf("expected redacted detail for coded error, got %q", detail)
	}
}
