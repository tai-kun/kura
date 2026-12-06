//go:build linux

package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

type stubSecretBackend struct {
	data      map[string]string
	getErr    error
	setErr    error
	deleteErr error
	getCalls  int
	setCalls  int
	delCalls  int
}

func (s *stubSecretBackend) Get(_ context.Context, key string) (string, error) {
	s.getCalls++
	if s.getErr != nil {
		return "", s.getErr
	}
	v, ok := s.data[key]
	if !ok {
		return "", domain.NewCodedError(domain.ErrCodeSecretNotFound, map[string]any{"key": key})
	}
	return v, nil
}

func (s *stubSecretBackend) Set(_ context.Context, key, value string) error {
	s.setCalls++
	if s.setErr != nil {
		return s.setErr
	}
	if s.data == nil {
		s.data = map[string]string{}
	}
	s.data[key] = value
	return nil
}

func (s *stubSecretBackend) Delete(_ context.Context, key string) error {
	s.delCalls++
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.data, key)
	return nil
}

func TestSecretServiceStore_PrefersDBusWithoutSecretTool(t *testing.T) {
	// Arrange
	dbusStub := &stubSecretBackend{data: map[string]string{}}
	cliStub := &stubSecretBackend{
		getErr:    errors.New("secret-tool not installed"),
		setErr:    errors.New("secret-tool not installed"),
		deleteErr: errors.New("secret-tool not installed"),
	}
	store := &secretServiceStore{dbusBackend: dbusStub, cliFallback: cliStub}
	ctx := context.Background()

	// Act & Assert: Set, Get (including multiline), Delete all succeed via D-Bus without invoking CLI
	secretVal := "line1\nline2-secret"
	if err := store.Set(ctx, "kura:profile:work:local", secretVal); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	got, err := store.Get(ctx, "kura:profile:work:local")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got != secretVal {
		t.Fatalf("got %q, want %q", got, secretVal)
	}
	if err := store.Delete(ctx, "kura:profile:work:local"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if cliStub.setCalls != 0 || cliStub.getCalls != 0 || cliStub.delCalls != 0 {
		t.Fatalf("expected CLI fallback not to be called when D-Bus succeeds, got %+v", cliStub)
	}
}

func TestSecretServiceStore_FallsBackToCLIWhenDBusUnavailable(t *testing.T) {
	// Arrange
	dbusStub := &stubSecretBackend{
		getErr:    errors.New("dbus unavailable"),
		setErr:    errors.New("dbus unavailable"),
		deleteErr: errors.New("dbus unavailable"),
	}
	cliStub := &stubSecretBackend{data: map[string]string{}}
	store := &secretServiceStore{dbusBackend: dbusStub, cliFallback: cliStub}
	ctx := context.Background()

	// Act
	if err := store.Set(ctx, "kura:profile:work:local", "fallback-secret"); err != nil {
		t.Fatalf("Set fallback failed: %v", err)
	}
	got, err := store.Get(ctx, "kura:profile:work:local")

	// Assert
	if err != nil || got != "fallback-secret" {
		t.Fatalf("Get fallback failed: got %q, err %v", got, err)
	}
	if cliStub.setCalls != 1 || cliStub.getCalls != 1 {
		t.Fatalf("expected CLI fallback to be called once each, got set=%d get=%d", cliStub.setCalls, cliStub.getCalls)
	}
}

func TestSecretServiceStore_DoesNotFallbackOnExplicitSecretNotFound(t *testing.T) {
	// Arrange
	dbusStub := &stubSecretBackend{data: map[string]string{}}
	cliStub := &stubSecretBackend{data: map[string]string{"kura:profile:work:local": "stale"}}
	store := &secretServiceStore{dbusBackend: dbusStub, cliFallback: cliStub}

	// Act
	_, err := store.Get(context.Background(), "kura:profile:work:local")

	// Assert
	if !isCodedSecretNotFound(err) {
		t.Fatalf("expected ErrCodeSecretNotFound, got %v", err)
	}
	if cliStub.getCalls != 0 {
		t.Fatalf("expected CLI fallback not to be called when D-Bus returned ErrCodeSecretNotFound")
	}
}

func TestSecretServiceStore_RejectsInvalidKey(t *testing.T) {
	// Arrange
	store := &secretServiceStore{dbusBackend: &stubSecretBackend{}}
	ctx := context.Background()

	// Act & Assert
	if err := store.Set(ctx, "bad\nkey", "val"); err == nil {
		t.Fatal("expected error for key with newline")
	}
	if err := store.Delete(ctx, ""); err == nil {
		t.Fatal("expected error for empty key")
	}
	if _, err := store.Get(ctx, "   "); !isCodedSecretNotFound(err) {
		t.Fatalf("expected ErrCodeSecretNotFound for blank key, got %v", err)
	}
}
