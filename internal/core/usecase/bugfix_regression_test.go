package usecase

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

type spySecretStore struct {
	data     map[string]string
	setCalls int
}

func (s *spySecretStore) Get(_ context.Context, key string) (string, error) {
	if s.data == nil {
		return "", os.ErrNotExist
	}
	v, ok := s.data[key]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}

func (s *spySecretStore) Set(_ context.Context, key, value string) error {
	s.setCalls++
	if s.data == nil {
		s.data = make(map[string]string)
	}
	s.data[key] = value
	return nil
}

func (s *spySecretStore) Delete(_ context.Context, key string) error {
	delete(s.data, key)
	return nil
}

type failingSnapshotsEngine struct {
	mockEngine
	snapshotsErr error
}

func (e *failingSnapshotsEngine) Snapshots(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
	return nil, e.snapshotsErr
}

type spyRepoMirror struct {
	pullCalls int
}

func (m *spyRepoMirror) SyncToRemote(context.Context, port.MirrorSyncRequest, func(domain.Progress)) (port.MirrorSyncResult, error) {
	return port.MirrorSyncResult{}, nil
}

func (m *spyRepoMirror) PullFromRemote(context.Context, port.MirrorPullRequest, func(domain.Progress)) (port.MirrorSyncResult, error) {
	m.pullCalls++
	return port.MirrorSyncResult{}, nil
}

type gdriveStubProvider struct{}

func (gdriveStubProvider) Type() string                                         { return "gdrive" }
func (gdriveStubProvider) DisplayNameKey() string                               { return "provider.gdrive.name" }
func (gdriveStubProvider) Capabilities() port.DestinationCapabilities           { return port.DestinationCapabilities{} }
func (gdriveStubProvider) ValidateOptions(map[string]any) error                 { return nil }
func (gdriveStubProvider) Preflight(context.Context, domain.TargetConfig) error { return nil }
func (gdriveStubProvider) ResolveRepo(context.Context, domain.TargetConfig) (port.RepoSpec, error) {
	return port.RepoSpec{URI: "gdrive:kura-backup"}, nil
}

func TestConnectExistingRepo_DoesNotSetSecretBeforeVerify(t *testing.T) {
	// Arrange
	cfgStore := &memConfigStore{cfg: domain.AppConfig{}}
	secrets := &spySecretStore{}
	eng := &failingSnapshotsEngine{snapshotsErr: errors.New("wrong password")}
	uc := NewMigrationUseCase(cfgStore, secrets, stubRegistry{provider: stubProvider{}}, eng, nil, nil, "kura")
	target := domain.TargetConfig{
		ID:                 "local",
		Type:               "local",
		Mode:               domain.TargetModeRestoreOnly,
		PasswordKeyringKey: "kura:profile:imported:local",
		Options:            map[string]any{"repo_path": t.TempDir()},
	}

	// Act
	_, err := uc.ConnectExistingRepo(context.Background(), "imported", "Imported", target, "secret-pass")

	// Assert
	if err == nil {
		t.Fatalf("expected ConnectExistingRepo to fail when Snapshots fails")
	}
	if secrets.setCalls != 0 {
		t.Fatalf("expected secrets.Set not to be called before verification succeeds, got %d call(s)", secrets.setCalls)
	}
}

func TestWatchExternalRuns_FallbackPreservesOperation(t *testing.T) {
	// Arrange
	runtimeDir := t.TempDir()
	progressCh := make(chan domain.Progress, 4)
	completedCh := make(chan domain.RunRecord, 4)
	sink := &recordingEventSink{progressCh: progressCh, completedCh: completedCh}
	now := time.Now().UTC()
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: &memConfigStore{cfg: domain.AppConfig{}},
		History:     &memHistoryStore{},
		Registry:    stubRegistry{provider: gdriveStubProvider{}},
		Engine:      &mockEngine{},
		Locker:      stubLocker{},
		Events:      sink,
		Inspector:   stubInspector{alive: map[int]bool{os.Getpid(): true}},
		RuntimeDir:  runtimeDir,
	})
	uc.nowFn = func() time.Time { return now }
	uc.writeActiveRunFile(externalActiveRunState{
		RunID:         "sync-ext-1",
		ProfileID:     "work",
		TargetID:      "gdrive",
		Operation:     domain.RunOpSync,
		TriggerSource: domain.TriggerSchedule,
		PID:           os.Getpid(),
		StartedAt:     now,
		UpdatedAt:     now,
		Percent:       50,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Act
	go uc.WatchExternalRuns(ctx, 20*time.Millisecond)
	select {
	case <-progressCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for external progress event")
	}
	entries, err := os.ReadDir(filepath.Join(runtimeDir, "active-runs"))
	if err != nil {
		t.Fatalf("read active-runs dir: %v", err)
	}
	for _, e := range entries {
		if err := os.Remove(filepath.Join(runtimeDir, "active-runs", e.Name())); err != nil {
			t.Fatalf("remove active-run file: %v", err)
		}
	}
	var rec domain.RunRecord
	select {
	case rec = <-completedCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for external completion event")
	}

	// Assert
	if rec.Operation != domain.RunOpSync {
		t.Fatalf("expected fallback RunRecord.Operation to preserve %q, got %q", domain.RunOpSync, rec.Operation)
	}
}

func TestPullFromMirror_RejectsUnsafeDestDir(t *testing.T) {
	// Arrange
	cfg := domain.AppConfig{
		Profiles: []domain.Profile{
			{
				ID:      "work",
				Name:    "Work",
				Enabled: true,
				Targets: []domain.TargetConfig{
					{ID: "gdrive", Type: "gdrive", Enabled: true},
				},
			},
		},
	}
	mirror := &spyRepoMirror{}
	uc := NewRestoreUseCase(&memConfigStore{cfg: cfg}, &memHistoryStore{}, stubRegistry{provider: gdriveStubProvider{}}, &mockEngine{}, nil, "kura", t.TempDir())
	uc.SetMirror(mirror)

	// Act & Assert
	for _, unsafeDir := range []string{"/", "relative/path"} {
		_, err := uc.PullFromMirror(context.Background(), "work", "gdrive", unsafeDir)
		if err == nil {
			t.Fatalf("expected PullFromMirror to reject unsafe destLocalDir %q", unsafeDir)
		}
	}
	if mirror.pullCalls != 0 {
		t.Fatalf("expected mirror.PullFromRemote not to be called for unsafe destLocalDir, got %d call(s)", mirror.pullCalls)
	}
}

func TestSelectAllowedPackageExt_AmbiguousPreferredExtFailsClosed(t *testing.T) {
	// Arrange
	assets := []domain.ReleaseAsset{
		{Name: "kura_v1.0.0_linux_amd64.tar.gz"},
		{Name: "kura_v1.0.0-extra_linux_amd64.tar.gz"},
		{Name: "kura_v1.0.0_linux_amd64.AppImage"},
	}

	// Act
	got := selectAllowedPackageExt(assets, "linux", "amd64")

	// Assert
	if got != "" {
		t.Fatalf("expected empty extension when preferred extension .tar.gz matches multiple assets, got %q", got)
	}
}
