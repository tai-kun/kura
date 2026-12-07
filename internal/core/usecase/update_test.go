package usecase

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestIsNewerVersion_SemVer200Precedence(t *testing.T) {
	// Act & Assert
	if !isNewerVersion("v1.0.0", "v1.0.0-rc.1") {
		t.Fatalf("expected stable 1.0.0 to be newer than 1.0.0-rc.1")
	}
	if isNewerVersion("v1.0.0-rc.1", "v1.0.0") {
		t.Fatalf("expected prerelease 1.0.0-rc.1 not to be newer than stable 1.0.0")
	}
	if isNewerVersion("v1.0.1-alpha.1", "v1.0.0") {
		t.Fatalf("expected stable 1.0.0 not to auto-upgrade to prerelease 1.0.1-alpha.1")
	}
	if isNewerVersion("v0.9.0", "v1.0.0") {
		t.Fatalf("expected downgrade 0.9.0 -> 1.0.0 to be rejected")
	}
	if !isNewerVersion("v1.0.0-rc.2", "v1.0.0-rc.1") {
		t.Fatalf("expected 1.0.0-rc.2 > 1.0.0-rc.1")
	}
	// git describe post-release / dirty builds must never be downgraded to their base tag
	if isNewerVersion("v0.2.2", "v0.2.2-1-g90cf20a") {
		t.Fatalf("expected v0.2.2 not to be newer than post-release v0.2.2-1-g90cf20a")
	}
	if isNewerVersion("v0.2.2", "v0.2.2-dirty") {
		t.Fatalf("expected v0.2.2 not to be newer than dirty build v0.2.2-dirty")
	}
	if isNewerVersion("v0.2.2", "v0.2.2-1-g90cf20a-dirty") {
		t.Fatalf("expected v0.2.2 not to be newer than dirty post-release v0.2.2-1-g90cf20a-dirty")
	}
	if !isNewerVersion("v0.2.3", "v0.2.2-1-g90cf20a") {
		t.Fatalf("expected v0.2.3 to be newer than post-release v0.2.2-1-g90cf20a")
	}
	if !isNewerVersion("v0.2.3", "v0.2.2-dirty") {
		t.Fatalf("expected v0.2.3 to be newer than dirty build v0.2.2-dirty")
	}
	if isNewerVersion("v0.2.2-1-g90cf20a", "v0.2.1") {
		t.Fatalf("expected git-describe candidate not to be treated as release")
	}
	if isNewerVersion("v0.2.2-rc.1", "v0.2.2-1-g90cf20a") {
		t.Fatalf("expected prerelease v0.2.2-rc.1 not to be newer than post-release v0.2.2-1-g90cf20a")
	}
	if !isNewerVersion("v0.2.2", "v0.2.2-rc.1-2-gabcdef0") {
		t.Fatalf("expected stable v0.2.2 to be newer than prerelease post-commit v0.2.2-rc.1-2-gabcdef0")
	}
	// Strict SemVer 2.0.0 validation and overflow-safe numeric prerelease comparison
	for _, invalid := range []string{"v01.2.3", "v1.0.0-01", "v+1.0.0", "v1.0.0+", "v1.0.0-rc 1"} {
		if _, ok := parseSemverStrict(invalid); ok {
			t.Fatalf("expected %q to be rejected by strict SemVer parser", invalid)
		}
	}
	if !isNewerVersion("v1.0.0-100000000000000000000", "v1.0.0-99999999999999999999") {
		t.Fatalf("expected overflow-safe numeric prerelease comparison")
	}
}

func TestUpdateUseCase_SkipVersionValidationAndUpgradeGuards(t *testing.T) {
	// Arrange
	cfgStore := &memUpdateConfigStore{cfg: domain.AppConfig{Updates: domain.UpdatesConfig{CheckEnabled: true}}}
	guards := &toggleGuards{}
	startedDownload := make(chan struct{})
	releaseDownload := make(chan struct{})
	var installCalls atomic.Int32
	src := &blockingReleaseSource{
		t: t,
		release: domain.ReleaseInfo{
			Version: "v0.3.0",
			Assets: []domain.ReleaseAsset{
				{Name: "kura_linux_amd64.tar.gz"},
			},
		},
		onDownload: func() {
			close(startedDownload)
			<-releaseDownload
		},
	}
	installer := &spyAppInstaller{calls: &installCalls}
	uc := NewUpdateUseCase(cfgStore, nil, src, installer, nil, nil, guards, "v0.2.3", "/usr/bin/kura")
	uc.SetUpgradeDir(t.TempDir())

	// Act & Assert: SkipVersion rejects invalid strings, accepts valid and empty
	if err := uc.SkipVersion(context.Background(), "not a version!"); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config error for bad SkipVersion, got %v", err)
	}
	if err := uc.SkipVersion(context.Background(), "v0.3.0"); err != nil {
		t.Fatalf("expected valid SkipVersion to succeed, got %v", err)
	}
	if err := uc.SkipVersion(context.Background(), ""); err != nil {
		t.Fatalf("expected empty SkipVersion to clear skip, got %v", err)
	}

	// Act: launch ApplyUpgrade, verify concurrent call is rejected, and trigger active job during download (TOCTOU)
	var wg sync.WaitGroup
	var firstErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		firstErr = uc.ApplyUpgrade(context.Background())
	}()
	<-startedDownload

	concurrentErr := uc.ApplyUpgrade(context.Background())
	guards.activeJobs.Store(1)
	close(releaseDownload)
	wg.Wait()

	// Assert
	if domain.ErrorCode(concurrentErr) != domain.ErrCodeUpgradeBlockedJob {
		t.Fatalf("expected concurrent ApplyUpgrade to be blocked, got %v", concurrentErr)
	}
	if domain.ErrorCode(firstErr) != domain.ErrCodeUpgradeBlockedJob {
		t.Fatalf("expected TOCTOU active job check to block ApplyAndRestart, got %v", firstErr)
	}
	if installCalls.Load() != 0 {
		t.Fatalf("expected installer not to be invoked when job started mid-download, got %d calls", installCalls.Load())
	}
}

type memUpdateConfigStore struct {
	mu  sync.Mutex
	cfg domain.AppConfig
}

func (m *memUpdateConfigStore) Load(_ context.Context) (domain.AppConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg, nil
}

func (m *memUpdateConfigStore) Save(_ context.Context, cfg domain.AppConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = cfg
	return nil
}

func (m *memUpdateConfigStore) ConfigPath() string { return "/tmp/config.toml" }

type toggleGuards struct {
	activeJobs   atomic.Int32
	activeMounts atomic.Int32
}

func (g *toggleGuards) ActiveJobCount() int   { return int(g.activeJobs.Load()) }
func (g *toggleGuards) ActiveMountCount() int { return int(g.activeMounts.Load()) }

type blockingReleaseSource struct {
	t          *testing.T
	release    domain.ReleaseInfo
	onDownload func()
}

func (b *blockingReleaseSource) Latest(_ context.Context) (domain.ReleaseInfo, error) {
	return b.release, nil
}

func (b *blockingReleaseSource) DownloadVerified(_ context.Context, _ domain.ReleaseInfo, dstPath string, _ func(int64, int64)) error {
	if b.onDownload != nil {
		b.onDownload()
	}
	writeTarGz(b.t, dstPath, []tarEntry{{name: "kura", body: "bin", typeflag: tar.TypeReg}})
	return nil
}

type spyAppInstaller struct {
	calls *atomic.Int32
}

func (s *spyAppInstaller) Mode() domain.InstallMode { return domain.InstallModeUserBinary }
func (s *spyAppInstaller) ApplyAndRestart(_ context.Context, _ string) error {
	s.calls.Add(1)
	return nil
}

func TestExtractUpgradeBinary_TarGzAndZipSafety(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	goodTar := filepath.Join(tmp, "good.tar.gz")
	writeTarGz(t, goodTar, []tarEntry{
		{name: "kura_linux_amd64", body: "elf-binary", typeflag: tar.TypeReg},
	})
	slipTar := filepath.Join(tmp, "slip.tar.gz")
	writeTarGz(t, slipTar, []tarEntry{
		{name: "../evil", body: "bad", typeflag: tar.TypeReg},
	})
	symlinkTar := filepath.Join(tmp, "sym.tar.gz")
	writeTarGz(t, symlinkTar, []tarEntry{
		{name: "kura", linkname: "/etc/passwd", typeflag: tar.TypeSymlink},
	})
	goodZip := filepath.Join(tmp, "good.zip")
	writeZip(t, goodZip, map[string]string{"kura_windows_arm64.exe": "pe-binary"})
	slipZip := filepath.Join(tmp, "slip.zip")
	writeZip(t, slipZip, map[string]string{"../kura.exe": "bad"})

	// Act
	extractedTar, errGoodTar := extractUpgradeBinary(goodTar, ".tar.gz", filepath.Join(tmp, "out-tar"), "linux", "amd64")
	_, errSlipTar := extractUpgradeBinary(slipTar, ".tar.gz", filepath.Join(tmp, "out-slip-tar"), "linux", "amd64")
	_, errSymTar := extractUpgradeBinary(symlinkTar, ".tar.gz", filepath.Join(tmp, "out-sym-tar"), "linux", "amd64")
	extractedZip, errGoodZip := extractUpgradeBinary(goodZip, ".zip", filepath.Join(tmp, "out-zip"), "windows", "arm64")
	_, errSlipZip := extractUpgradeBinary(slipZip, ".zip", filepath.Join(tmp, "out-slip-zip"), "windows", "amd64")

	// Assert
	if errGoodTar != nil || filepath.Base(extractedTar) != "kura_linux_amd64" {
		t.Fatalf("expected valid tar.gz extraction, got path=%q err=%v", extractedTar, errGoodTar)
	}
	if errSlipTar == nil {
		t.Fatalf("expected tar slip to be rejected")
	}
	if errSymTar == nil {
		t.Fatalf("expected symlink tar entry to be rejected")
	}
	if errGoodZip != nil || filepath.Base(extractedZip) != "kura_windows_arm64.exe" {
		t.Fatalf("expected valid zip extraction, got path=%q err=%v", extractedZip, errGoodZip)
	}
	if errSlipZip == nil {
		t.Fatalf("expected zip slip to be rejected")
	}
}

type tarEntry struct {
	name     string
	body     string
	linkname string
	typeflag byte
}

func writeTarGz(t *testing.T, dst string, entries []tarEntry) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create tar.gz: %v", err)
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o755,
			Size:     int64(len(e.body)),
			Typeflag: e.typeflag,
			Linkname: e.linkname,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if e.typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("write tar body: %v", err)
			}
		}
	}
	_ = tw.Close()
	_ = gz.Close()
}

func writeZip(t *testing.T, dst string, files map[string]string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer func() { _ = f.Close() }()
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write: %v", err)
		}
	}
	_ = zw.Close()
}

type countingReleaseSource struct {
	calls   atomic.Int32
	release domain.ReleaseInfo
}

func (c *countingReleaseSource) Latest(_ context.Context) (domain.ReleaseInfo, error) {
	c.calls.Add(1)
	return c.release, nil
}

func (c *countingReleaseSource) DownloadVerified(_ context.Context, _ domain.ReleaseInfo, _ string, _ func(int64, int64)) error {
	return nil
}

func TestUpdateUseCase_CheckUpdateOnStartupBypassesCacheWhenEnabled(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	hist := &memHistoryStore{
		cache: &domain.UpdateCacheRecord{
			LatestVersion: "v0.2.0",
			CheckedAt:     now.Add(-1 * time.Hour),
		},
	}
	cfgStore := &memUpdateConfigStore{
		cfg: domain.AppConfig{
			Updates: domain.UpdatesConfig{CheckEnabled: true, CheckIntervalHours: 24},
		},
	}
	src := &countingReleaseSource{release: domain.ReleaseInfo{Version: "v0.3.0"}}
	uc := NewUpdateUseCase(cfgStore, hist, src, nil, nil, nil, nil, "v0.1.0", "kura")
	uc.nowFn = func() time.Time { return now }

	// Act
	status, err := uc.CheckUpdateOnStartup(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("CheckUpdateOnStartup: %v", err)
	}
	if src.calls.Load() != 1 || status.Release == nil || status.Release.Version != "v0.3.0" {
		t.Fatalf("expected startup check to bypass 24h cache, got calls=%d status=%+v", src.calls.Load(), status)
	}

	// Arrange: disable automatic checks and verify startup skips network while manual force still checks
	cfgStore.cfg.Updates.CheckEnabled = false
	src.release = domain.ReleaseInfo{Version: "v0.4.0"}

	// Act
	disabledStatus, errDisabled := uc.CheckUpdateOnStartup(context.Background())
	manualStatus, errManual := uc.CheckUpdate(context.Background(), true)

	// Assert
	if errDisabled != nil || src.calls.Load() != 2 || disabledStatus.Release == nil || disabledStatus.Release.Version != "v0.3.0" {
		t.Fatalf("expected disabled startup check to use cache and manual force to fetch, got calls=%d disabled=%+v err=%v", src.calls.Load(), disabledStatus, errDisabled)
	}
	if errManual != nil || manualStatus.Release == nil || manualStatus.Release.Version != "v0.4.0" {
		t.Fatalf("expected manual CheckUpdate(force=true) to fetch latest, got status=%+v err=%v", manualStatus, errManual)
	}
}
