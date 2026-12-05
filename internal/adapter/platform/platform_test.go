//declscope:namespace factory

//go:build linux

package platform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestLinuxMountChecker_MountInfoAndMarkerFile(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	mountDir := filepath.Join(tmp, "backup_drive")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatalf("mkdir mountDir: %v", err)
	}
	mountInfo := filepath.Join(tmp, "mountinfo")
	line := "42 29 8:1 / " + mountDir + " rw,relatime - ext4 /dev/sdb1 rw\n"
	if err := os.WriteFile(mountInfo, []byte(line), 0o644); err != nil {
		t.Fatalf("write mountinfo: %v", err)
	}
	checker := &linuxMountChecker{mountInfoPath: mountInfo}

	// Act: missing marker file -> unmounted
	errMissingMarker := checker.VerifyMounted(context.Background(), mountDir, ".kura-target")

	// Act: create marker file -> passes
	if err := os.WriteFile(filepath.Join(mountDir, ".kura-target"), []byte("ok"), 0o644); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	errMounted := checker.VerifyMounted(context.Background(), mountDir, ".kura-target")

	// Assert
	if domain.ErrorCode(errMissingMarker) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected unmounted without marker, got %v", errMissingMarker)
	}
	if errMounted != nil {
		t.Fatalf("expected mounted with marker, got %v", errMounted)
	}
}

func TestFlockProcessLocker_PreventsOverlap(t *testing.T) {
	// Arrange
	locker := &flockProcessLocker{lockDir: t.TempDir()}

	// Act
	release, err1 := locker.Acquire(context.Background(), "work:local")
	_, err2 := locker.Acquire(context.Background(), "work:local")
	if release != nil {
		_ = release()
	}
	release3, err3 := locker.Acquire(context.Background(), "work:local")
	if release3 != nil {
		_ = release3()
	}

	// Assert
	if err1 != nil {
		t.Fatalf("first lock failed: %v", err1)
	}
	if domain.ErrorCode(err2) != domain.ErrCodeProcessLocked {
		t.Fatalf("expected overlap rejection %s, got %v", domain.ErrCodeProcessLocked, err2)
	}
	if err3 != nil {
		t.Fatalf("expected lock re-acquisition after release, got %v", err3)
	}
}

func TestRenderSystemdUnits_ContainsPersistentTrue(t *testing.T) {
	// Arrange
	job := domain.ScheduleJob{
		ID:         "backup-work-local",
		OnCalendar: "hourly",
		Command:    []string{"/usr/bin/kura", "run", "--profile", "work", "--target", "local"},
		Persistent: true,
	}

	// Act
	svc := renderSystemdService(job)
	tmr := renderSystemdTimer(job)

	// Assert
	if !strings.Contains(svc, `ExecStart="/usr/bin/kura" "run"`) {
		t.Fatalf("unexpected service unit: %s", svc)
	}
	if !strings.Contains(tmr, "Persistent=true") || !strings.Contains(tmr, "OnCalendar=hourly") {
		t.Fatalf("unexpected timer unit: %s", tmr)
	}
}
