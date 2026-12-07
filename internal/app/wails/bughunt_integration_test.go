//declscope:namespace services

package wailsapp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/adapter/store"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/usecase"
)

type bughuntTOMLCodec struct{}

func (bughuntTOMLCodec) MarshalProfile(p domain.Profile) ([]byte, error) {
	return store.MarshalProfileTOML(p)
}

func (bughuntTOMLCodec) UnmarshalProfile(data []byte) (domain.Profile, error) {
	return store.UnmarshalProfileTOML(data)
}

type bughuntEngine struct {
	countingEngine
	snapshotsErr error
	snapshotsFn  func(spec port.RepoSpec) ([]domain.SnapshotInfo, error)
	unmountErr   error
}

func (e *bughuntEngine) Snapshots(_ context.Context, spec port.RepoSpec, _ []string, _ []string) ([]domain.SnapshotInfo, error) {
	if e.snapshotsFn != nil {
		return e.snapshotsFn(spec)
	}
	if e.snapshotsErr != nil {
		return nil, e.snapshotsErr
	}
	return e.countingEngine.Snapshots(context.Background(), spec, nil, nil)
}

func (e *bughuntEngine) Mount(_ context.Context, _ port.RepoSpec, _ []string, _ string) (func() error, error) {
	return func() error { return e.unmountErr }, nil
}

// Bug 1: RecoveryConfig.UploadLimitKiB uses json:"uploadLimitKib" (lowercase b) in Go,
// whereas the frontend TypeScript IPC contract (frontend/src/types/kura.ts, kura.ts, TargetEditor.tsx)
// expects "uploadLimitKiB". Serialized profiles returned by ProfileService omit "uploadLimitKiB",
// causing TargetEditor to see undefined.
func TestBugHunt_RecoveryConfigJSONTagMatchesFrontendContract(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.3.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	ctx := context.Background()

	tmpBase := t.TempDir()
	profile := config.NewLocalFirstProfile(
		"work",
		"Work",
		[]string{filepath.Join(tmpBase, "src")},
		filepath.Join(tmpBase, "hdd", "repo"),
		"",
		"",
	)
	profile.Targets[0].Recovery.UploadLimitKiB = 4096

	// Act
	if _, err := svc.SaveProfile(ctx, profile, "top-secret-password-123", false); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	listed, err := svc.ListProfiles(ctx)
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	raw, err := json.Marshal(listed)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	var decoded []struct {
		Targets []struct {
			Recovery map[string]any `json:"recovery"`
		} `json:"targets"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	// Assert
	if len(decoded) != 1 || len(decoded[0].Targets) != 1 {
		t.Fatalf("unexpected decoded profiles: %+v", decoded)
	}
	val, ok := decoded[0].Targets[0].Recovery["uploadLimitKiB"]
	if !ok {
		t.Fatalf("expected JSON key \"uploadLimitKiB\" matching frontend/src/types/kura.ts, got recovery map %v", decoded[0].Targets[0].Recovery)
	}
	if val != float64(4096) {
		t.Fatalf("expected uploadLimitKiB=4096, got %v", val)
	}
}

// Bug 2: ProfileService.SaveProfile does not delete orphaned keyring secrets
// when an existing target is removed from a profile.
func TestBugHunt_SaveProfileDeletesOrphanedSecretWhenTargetRemoved(t *testing.T) {
	// Arrange
	cfgStore := &memConfig{cfg: config.DefaultAppConfig("0.3.0")}
	secrets := memSecrets{}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	svc := NewProfileService(cfgStore, reg, nil, nil, nil, secrets, nil, "kura")
	ctx := context.Background()

	tmpBase := t.TempDir()
	profile := config.NewLocalFirstProfile(
		"work",
		"Work",
		[]string{filepath.Join(tmpBase, "src")},
		filepath.Join(tmpBase, "hdd", "repo-1"),
		"",
		"",
	)
	secondary := profile.Targets[0]
	secondary.ID = "local-2"
	secondary.Primary = false
	secondary.PasswordKeyringKey = "kura:profile:work:local-2"
	secondary.Options = map[string]any{"repo_path": filepath.Join(tmpBase, "hdd", "repo-2")}
	profile.Targets = append(profile.Targets, secondary)

	if _, err := svc.SaveProfile(ctx, profile, "top-secret-password-123", false); err != nil {
		t.Fatalf("initial SaveProfile: %v", err)
	}
	if secrets["kura:profile:work:local-2"] == "" {
		t.Fatalf("precondition failed: expected secondary secret to be stored")
	}

	// Act: remove the secondary target and save the updated profile.
	profile.Targets = profile.Targets[:1]
	if _, err := svc.SaveProfile(ctx, profile, "", false); err != nil {
		t.Fatalf("updated SaveProfile: %v", err)
	}

	// Assert
	if _, orphaned := secrets["kura:profile:work:local-2"]; orphaned {
		t.Fatalf("expected removed target's keyring secret kura:profile:work:local-2 to be deleted, but it remained orphaned")
	}
	if secrets["kura:profile:work:local"] != "top-secret-password-123" {
		t.Fatalf("expected remaining primary target secret to stay intact")
	}
}

// Bug 3: MigrationUseCase.ConnectExistingRepo (via ProfileService.ConnectExistingRepo)
// overwrites an existing profile's keyring secret before verifying the repository,
// and on verification failure rollbackSecret() does not restore the previous secret.
func TestBugHunt_ConnectExistingRepoRestoresPreviousSecretOnFailure(t *testing.T) {
	// Arrange
	tmpBase := t.TempDir()
	existing := config.NewLocalFirstProfile(
		"work",
		"Work",
		[]string{filepath.Join(tmpBase, "src")},
		filepath.Join(tmpBase, "hdd", "repo-old"),
		"",
		"",
	)
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{existing}
	cfgStore := &memConfig{cfg: cfg}
	secrets := memSecrets{
		"kura:profile:work:local": "original-valid-password-123",
	}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	eng := &bughuntEngine{
		snapshotsErr: domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": "wrong password"}),
	}
	migUC := usecase.NewMigrationUseCase(cfgStore, secrets, reg, eng, nil, bughuntTOMLCodec{}, "kura")
	svc := NewProfileService(cfgStore, reg, nil, nil, migUC, secrets, eng, "kura")

	newTarget := existing.Targets[0]
	newTarget.Options = map[string]any{"repo_path": filepath.Join(tmpBase, "hdd", "repo-new")}

	// Act
	_, err := svc.ConnectExistingRepo(context.Background(), "work", "Work", newTarget, "wrong-password-attempt-999")

	// Assert
	if err == nil {
		t.Fatalf("expected ConnectExistingRepo to fail when repository verification fails")
	}
	if got := secrets["kura:profile:work:local"]; got != "original-valid-password-123" {
		t.Fatalf("expected previous keyring secret to be restored on ConnectExistingRepo failure, got %q", got)
	}
}

// Bug 4: ProfileService.ConnectExistingRepo does not call onProfileMutated,
// so RestoreService.snapshotCache continues serving stale snapshots from the old repo.
func TestBugHunt_ConnectExistingRepoInvalidatesSnapshotCache(t *testing.T) {
	// Arrange
	tmpBase := t.TempDir()
	oldRepo := filepath.Join(tmpBase, "hdd", "repo-old")
	newRepo := filepath.Join(tmpBase, "hdd", "repo-new")
	existing := config.NewLocalFirstProfile("work", "Work", []string{filepath.Join(tmpBase, "src")}, oldRepo, "", "")
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{existing}
	cfgStore := &memConfig{cfg: cfg}
	secrets := memSecrets{"kura:profile:work:local": "old-secret-password-123"}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))

	eng := &bughuntEngine{
		snapshotsFn: func(spec port.RepoSpec) ([]domain.SnapshotInfo, error) {
			if spec.URI == newRepo {
				return []domain.SnapshotInfo{{ID: "bbbb2222", ShortID: "bbbb2222"}}, nil
			}
			return []domain.SnapshotInfo{{ID: "aaaa1111", ShortID: "aaaa1111"}}, nil
		},
	}

	migUC := usecase.NewMigrationUseCase(cfgStore, secrets, reg, eng, nil, bughuntTOMLCodec{}, "kura")
	restoreUC := usecase.NewRestoreUseCase(cfgStore, nil, reg, eng, nil, "kura", filepath.Join(t.TempDir(), "mounts"))
	profileSvc := NewProfileService(cfgStore, reg, nil, nil, migUC, secrets, eng, "kura")
	restoreSvc := NewRestoreService(restoreUC)
	profileSvc.SetOnProfileMutated(func(profileID string) {
		restoreSvc.InvalidateSnapshots(profileID, "")
	})

	ctx := context.Background()

	// Warm the snapshot cache with the old repository.
	before, err := restoreSvc.ListSnapshots(ctx, "work", "local")
	if err != nil || len(before) != 1 || before[0].ID != "aaaa1111" {
		t.Fatalf("precondition failed: before=%+v err=%v", before, err)
	}

	// Act: reconnect profile "work" to newRepo.
	reconnectedTarget := existing.Targets[0]
	reconnectedTarget.Options = map[string]any{"repo_path": newRepo}
	if _, err := profileSvc.ConnectExistingRepo(ctx, "work", "Work", reconnectedTarget, "new-secret-password-456"); err != nil {
		t.Fatalf("ConnectExistingRepo: %v", err)
	}
	after, err := restoreSvc.ListSnapshots(ctx, "work", "local")
	if err != nil {
		t.Fatalf("ListSnapshots after ConnectExistingRepo: %v", err)
	}

	// Assert
	if len(after) != 1 || after[0].ID != "bbbb2222" {
		t.Fatalf("expected snapshot cache to be invalidated after ConnectExistingRepo and return bbbb2222, got %+v", after)
	}
}

// Bug 5: MigrationUseCase.PreviewImportTOML (via ProfileService.PreviewImportTOML)
// calls os.Stat(p) without expanding leading "~", falsely flagging existing ~/...
// preset folders as missing on all platforms.
func TestBugHunt_PreviewImportTOMLExpandsTildePaths(t *testing.T) {
	// Arrange
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	docsDir := filepath.Join(fakeHome, "Documents")
	if err := os.MkdirAll(docsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	profile := config.NewLocalFirstProfile(
		"portable",
		"Portable",
		[]string{"~/Documents"},
		filepath.Join(t.TempDir(), "repo"),
		"",
		"",
	)
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{profile}
	cfgStore := &memConfig{cfg: cfg}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	migUC := usecase.NewMigrationUseCase(cfgStore, memSecrets{}, reg, nil, nil, bughuntTOMLCodec{}, "kura")
	svc := NewProfileService(cfgStore, reg, nil, nil, migUC, memSecrets{}, nil, "kura")

	exported, err := svc.ExportProfileTOML(context.Background(), "portable")
	if err != nil {
		t.Fatalf("ExportProfileTOML: %v", err)
	}

	// Act
	preview, err := svc.PreviewImportTOML(exported)
	if err != nil {
		t.Fatalf("PreviewImportTOML: %v", err)
	}

	// Assert
	if len(preview.MissingPaths) != 0 {
		t.Fatalf("expected existing ~/Documents folder not to be flagged as missing, got %+v", preview.MissingPaths)
	}
}

// Bug 6: RestoreUseCase.UnmountSnapshot (via RestoreService.UnmountSnapshot)
// deletes the mount from u.mounts before calling tm.unmount(). When unmount fails
// (e.g. device busy), the still-mounted FUSE filesystem disappears from ListActiveMounts
// and is never retried by UnmountAll.
func TestBugHunt_UnmountSnapshotKeepsTrackingMountWhenUnmountFails(t *testing.T) {
	// Arrange
	tmpBase := t.TempDir()
	profile := config.NewLocalFirstProfile(
		"work",
		"Work",
		[]string{filepath.Join(tmpBase, "src")},
		filepath.Join(tmpBase, "repo"),
		"",
		"",
	)
	cfg := config.DefaultAppConfig("0.3.0")
	cfg.Profiles = []domain.Profile{profile}
	cfgStore := &memConfig{cfg: cfg}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	eng := &bughuntEngine{unmountErr: errors.New("device or resource busy")}

	restoreUC := usecase.NewRestoreUseCase(cfgStore, nil, reg, eng, nil, "kura", filepath.Join(t.TempDir(), "mounts"))
	svc := NewRestoreService(restoreUC)

	mount, err := svc.MountSnapshot(context.Background(), "work", "local")
	if err != nil {
		t.Fatalf("MountSnapshot: %v", err)
	}

	// Act
	unmountErr := svc.UnmountSnapshot(mount.ID)
	active := svc.ListActiveMounts()

	// Assert
	if unmountErr == nil {
		t.Fatalf("expected UnmountSnapshot to return unmount error")
	}
	if len(active) != 1 || active[0].ID != mount.ID {
		t.Fatalf("expected mount %q to remain tracked after failed unmount so UnmountAll/guards can handle it, got %+v", mount.ID, active)
	}
}
