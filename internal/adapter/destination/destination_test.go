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

	mountRoot := filepath.Join(t.TempDir(), "usb")
	targetLocal := domain.TargetConfig{
		ID:   "local",
		Type: "local",
		Options: map[string]any{
			"repo_path":   filepath.Join(mountRoot, "repo"),
			"mount_point": mountRoot,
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
	mountRoot := filepath.Join(t.TempDir(), "usb")
	target := domain.TargetConfig{
		ID:      "local",
		Type:    "local",
		Options: map[string]any{"repo_path": filepath.Join(mountRoot, "repo"), "mount_point": mountRoot},
	}

	// Act
	err := local.Preflight(context.Background(), target)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected fail-closed %s when mountChecker is nil, got %v", domain.ErrCodeTargetUnmounted, err)
	}
}

func TestLocalProvider_RejectsURISchemeAndOutsideMountPoint(t *testing.T) {
	// Arrange
	local := NewLocalProvider(stubMountChecker{})

	// Act
	errScheme := local.ValidateOptions(map[string]any{"repo_path": "sftp:user@host:/repo"})
	errRel := local.ValidateOptions(map[string]any{"repo_path": "relative/repo"})
	errOutside := local.ValidateOptions(map[string]any{
		"repo_path":   "/tmp/evil",
		"mount_point": "/mnt/usb",
	})
	errMarker := local.ValidateOptions(map[string]any{
		"repo_path":   "/mnt/usb/repo",
		"mount_point": "/mnt/usb",
		"marker_file": "../etc/passwd",
	})

	// Assert
	if domain.ErrorCode(errScheme) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for URI scheme, got %v", errScheme)
	}
	if domain.ErrorCode(errRel) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for relative path, got %v", errRel)
	}
	if domain.ErrorCode(errOutside) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for repo outside mount_point, got %v", errOutside)
	}
	if domain.ErrorCode(errMarker) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for traversal marker_file, got %v", errMarker)
	}
}

func TestGDriveProvider_RejectsConnectionStringAndTraversal(t *testing.T) {
	// Arrange
	gdrive := NewGDriveProvider("")

	// Act
	errConnStr := gdrive.ValidateOptions(map[string]any{
		"rclone_remote": ":local,copy_links=true",
		"repo_subpath":  "KuraBackups/work",
	})
	errTraversal := gdrive.ValidateOptions(map[string]any{
		"rclone_remote": "kura-gdrive",
		"repo_subpath":  "../escape",
	})
	errLeadingDash := gdrive.ValidateOptions(map[string]any{
		"rclone_remote": "kura-gdrive",
		"repo_subpath":  "-evil",
	})

	// Assert
	if domain.ErrorCode(errConnStr) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for connection string remote, got %v", errConnStr)
	}
	if domain.ErrorCode(errTraversal) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for traversal subpath, got %v", errTraversal)
	}
	if domain.ErrorCode(errLeadingDash) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for leading-dash subpath, got %v", errLeadingDash)
	}
}

func TestLocalProvider_RejectsRootMountPoint(t *testing.T) {
	// Arrange
	local := NewLocalProvider(stubMountChecker{})

	// Act
	err := local.ValidateOptions(map[string]any{
		"repo_path":   "/tmp/repo",
		"mount_point": "/",
	})

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for root mount_point, got %v", err)
	}
}

func TestLocalProvider_ExpandsLeadingTilde(t *testing.T) {
	// Arrange
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	local := NewLocalProvider(stubMountChecker{})
	target := domain.TargetConfig{
		ID:      "local-home",
		Type:    "local",
		Options: map[string]any{"repo_path": "~/Backups/kura/personal"},
	}

	// Act
	spec, err := local.ResolveRepo(context.Background(), target)

	// Assert
	if err != nil {
		t.Fatalf("expected tilde repo_path to validate and resolve, got %v", err)
	}
	want := filepath.Join(fakeHome, "Backups", "kura", "personal")
	if spec.URI != want {
		t.Fatalf("expected resolved URI %q, got %q", want, spec.URI)
	}
	if _, err := os.Stat(fakeHome); err != nil {
		t.Fatalf("unexpected temp home stat error: %v", err)
	}
}
