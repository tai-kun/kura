package destination

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/tai-kun/kura/internal/adapter/engine"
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

func TestGDriveProvider_ResolveRepoPacingProfiles(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	rcloneConf := filepath.Join(tmp, "rclone.conf")
	if err := engine.WriteGDriveRemote(rcloneConf, "shared-remote", `{"access_token":"tok"}`, "", ""); err != nil {
		t.Fatalf("WriteGDriveRemote shared: %v", err)
	}
	if err := engine.WriteGDriveRemote(rcloneConf, "custom-remote", `{"access_token":"tok"}`, "custom-client-id.apps.googleusercontent.com", "secret"); err != nil {
		t.Fatalf("WriteGDriveRemote custom: %v", err)
	}
	provider := NewGDriveProvider(rcloneConf)

	// Act
	sharedSpec, errShared := provider.ResolveRepo(context.Background(), domain.TargetConfig{
		Options: map[string]any{"rclone_remote": "shared-remote", "repo_subpath": "Kura/work"},
	})
	customSpec, errCustom := provider.ResolveRepo(context.Background(), domain.TargetConfig{
		Options: map[string]any{"rclone_remote": "custom-remote", "repo_subpath": "Kura/work", "custom_client_id_enabled": true},
	})
	flagTrueNoClientSpec, errFlagTrue := provider.ResolveRepo(context.Background(), domain.TargetConfig{
		Options: map[string]any{"rclone_remote": "shared-remote", "repo_subpath": "Kura/work", "custom_client_id_enabled": true},
	})
	flagFalseWithClientSpec, errFlagFalse := provider.ResolveRepo(context.Background(), domain.TargetConfig{
		Options: map[string]any{"rclone_remote": "custom-remote", "repo_subpath": "Kura/work", "custom_client_id_enabled": false},
	})

	// Assert
	if errShared != nil || errCustom != nil || errFlagTrue != nil || errFlagFalse != nil {
		t.Fatalf("ResolveRepo failed: shared=%v custom=%v flagTrue=%v flagFalse=%v", errShared, errCustom, errFlagTrue, errFlagFalse)
	}
	if sharedSpec.RcloneConnections != 2 || sharedSpec.Env["RESTIC_PACK_SIZE"] != "64" || sharedSpec.Env["RCLONE_TPSLIMIT"] != "2" || sharedSpec.Env["RCLONE_DRIVE_PACER_MIN_SLEEP"] != "500ms" || sharedSpec.Env["RCLONE_DRIVE_CHUNK_SIZE"] != "32M" || sharedSpec.Env["RCLONE_LOW_LEVEL_RETRIES"] != "25" {
		t.Fatalf("unexpected shared gdrive RepoSpec: %+v", sharedSpec)
	}
	if customSpec.RcloneConnections != 4 || customSpec.Env["RESTIC_PACK_SIZE"] != "64" || customSpec.Env["RCLONE_TPSLIMIT"] != "8" || customSpec.Env["RCLONE_DRIVE_PACER_MIN_SLEEP"] != "100ms" || customSpec.Env["RCLONE_DRIVE_CHUNK_SIZE"] != "64M" || customSpec.Env["RCLONE_LOW_LEVEL_RETRIES"] != "20" {
		t.Fatalf("unexpected custom gdrive RepoSpec: %+v", customSpec)
	}
	if flagTrueNoClientSpec.RcloneConnections != 2 || flagTrueNoClientSpec.Env["RCLONE_TPSLIMIT"] != "2" {
		t.Fatalf("expected shared fallback when custom_client_id_enabled=true but rclone.conf lacks client_id, got %+v", flagTrueNoClientSpec)
	}
	if flagFalseWithClientSpec.RcloneConnections != 4 || flagFalseWithClientSpec.Env["RCLONE_TPSLIMIT"] != "8" {
		t.Fatalf("expected custom profile when rclone.conf has client_id even if flag=false, got %+v", flagFalseWithClientSpec)
	}
}
