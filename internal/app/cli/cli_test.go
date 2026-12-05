package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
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

type stubConfigStore struct{}

func (stubConfigStore) Load(context.Context) (domain.AppConfig, error) {
	return domain.AppConfig{}, nil
}
func (stubConfigStore) Save(context.Context, domain.AppConfig) error { return nil }
func (stubConfigStore) ConfigPath() string                           { return "" }

type stubEnvChecker struct{ healthy bool }

func (c stubEnvChecker) Check(_ context.Context, _ domain.AppConfig, ver string) domain.EnvHealth {
	return domain.EnvHealth{Healthy: c.healthy, AppVersion: ver, OS: "linux", Arch: "amd64"}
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
