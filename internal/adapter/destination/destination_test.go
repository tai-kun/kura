package destination

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

type stubMountChecker struct {
	err error
}

func (s stubMountChecker) VerifyMounted(_ context.Context, _, _ string) error {
	return s.err
}

func TestRegistryAndLocalProvider(t *testing.T) {
	// Arrange
	unmountedErr := domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": "/mnt/usb"})
	local := NewLocalProvider(stubMountChecker{err: unmountedErr})
	rcloneCfg := filepath.Join(t.TempDir(), "rclone.conf")
	if err := os.WriteFile(rcloneCfg, []byte("[kura-gdrive]\ntype = drive\n"), 0o600); err != nil {
		t.Fatalf("write rclone.conf: %v", err)
	}
	gdrive := NewGDriveProvider(rcloneCfg)
	reg := NewRegistry(local, gdrive)

	targetLocal := domain.TargetConfig{
		ID:   "local",
		Type: "local",
		Options: map[string]any{
			"repo_path":   "/mnt/usb/repo",
			"mount_point": "/mnt/usb",
			"marker_file": ".kura-target",
		},
	}
	targetGDrive := domain.TargetConfig{
		ID:   "gdrive",
		Type: "gdrive",
		Options: map[string]any{
			"rclone_remote": "kura-gdrive",
			"repo_subpath":  "KuraBackups/work",
		},
	}

	// Act
	list := reg.List()
	preflightErr := local.Preflight(context.Background(), targetLocal)
	gdSpec, gdErr := gdrive.ResolveRepo(context.Background(), targetGDrive)

	// Assert
	if len(list) != 2 {
		t.Fatalf("expected 2 providers, got %d", len(list))
	}
	if domain.ErrorCode(preflightErr) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected unmounted error, got %v", preflightErr)
	}
	if gdErr != nil {
		t.Fatalf("ResolveRepo gdrive failed: %v", gdErr)
	}
	if gdSpec.URI != "rclone:kura-gdrive:KuraBackups/work" {
		t.Fatalf("unexpected gdrive URI: %q", gdSpec.URI)
	}
	if gdSpec.Env["RCLONE_CONFIG"] != rcloneCfg {
		t.Fatalf("expected isolated RCLONE_CONFIG=%q, got %q", rcloneCfg, gdSpec.Env["RCLONE_CONFIG"])
	}
}

func TestLocalProvider_FailClosedWhenMountCheckerNil(t *testing.T) {
	// Arrange
	local := NewLocalProvider(nil)
	target := domain.TargetConfig{
		ID:      "local",
		Type:    "local",
		Options: map[string]any{"repo_path": "/mnt/usb/repo", "mount_point": "/mnt/usb"},
	}

	// Act
	err := local.Preflight(context.Background(), target)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected fail-closed %s when mountChecker is nil, got %v", domain.ErrCodeTargetUnmounted, err)
	}
}
