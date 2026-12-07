//go:build linux

//declscope:namespace factory

package platform

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestSystemdScheduler_Sync_RetainsServiceUnitWhenJobIDEndsWithTimer(t *testing.T) {
	// Arrange
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	unitDir := t.TempDir()
	scheduler := &systemdScheduler{unitDir: unitDir}
	jobs := []domain.ScheduleJob{
		{
			ID:         "nightly.timer",
			OnCalendar: "daily",
			Command:    []string{"/usr/bin/kura", "run", "--profile", "work"},
			Persistent: true,
		},
	}

	// Act
	if err := scheduler.Sync(context.Background(), jobs); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}

	// Assert
	servicePath := filepath.Join(unitDir, "kura-nightly.timer.service")
	timerPath := filepath.Join(unitDir, "kura-nightly.timer.timer")
	if _, err := os.Stat(timerPath); err != nil {
		t.Fatalf("expected timer unit %s to exist: %v", timerPath, err)
	}
	if _, err := os.Stat(servicePath); err != nil {
		t.Fatalf("expected service unit %s to remain after Sync, but it was removed: %v", servicePath, err)
	}
}

func TestNewBundle_LinuxSchedulerRespectsXDGConfigHome(t *testing.T) {
	// Arrange
	tmpHome := t.TempDir()
	customXDGConfig := filepath.Join(t.TempDir(), "custom-xdg-config")
	t.Setenv("HOME", tmpHome)
	t.Setenv("XDG_CONFIG_HOME", customXDGConfig)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")

	bundle, err := NewBundle()
	if err != nil {
		t.Fatalf("NewBundle failed: %v", err)
	}
	jobs := []domain.ScheduleJob{
		{
			ID:         "daily-backup",
			OnCalendar: "daily",
			Command:    []string{"/usr/bin/kura", "run", "--profile", "work"},
			Persistent: true,
		},
	}

	// Act
	if err := bundle.Scheduler.Sync(context.Background(), jobs); err != nil {
		t.Fatalf("Scheduler.Sync failed: %v", err)
	}

	// Assert
	expectedDir := filepath.Join(customXDGConfig, "systemd", "user")
	servicePath := filepath.Join(expectedDir, "kura-daily-backup.service")
	timerPath := filepath.Join(expectedDir, "kura-daily-backup.timer")
	if _, err := os.Stat(servicePath); err != nil {
		t.Fatalf("expected systemd service unit under XDG_CONFIG_HOME (%s): %v", servicePath, err)
	}
	if _, err := os.Stat(timerPath); err != nil {
		t.Fatalf("expected systemd timer unit under XDG_CONFIG_HOME (%s): %v", timerPath, err)
	}
}
