package wailsapp_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/adapter/updater"
	wailsapp "github.com/tai-kun/kura/internal/app/wails"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/usecase"
)

func TestUpdaterE2E_FullSignedLifecycleAndSecurityMatrix(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX binary execution E2E runs on Linux/macOS")
	}

	// Arrange: build real cmd/kura-sign binary and real test v0.2.1 & v0.2.2 executables
	tmp := t.TempDir()
	signBin := filepath.Join(tmp, "kura-sign")
	buildGoBinary(t, signBin, "../../../cmd/kura-sign", "")

	pubKey, privSeed, err := updater.GenerateReleaseKeyPair()
	if err != nil {
		t.Fatalf("GenerateReleaseKeyPair: %v", err)
	}
	keyFile := filepath.Join(tmp, "release.key")
	if err := os.WriteFile(keyFile, []byte(privSeed+"\n"), 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}

	targetBin := filepath.Join(tmp, "installed", "kura")
	if err := os.MkdirAll(filepath.Dir(targetBin), 0o700); err != nil {
		t.Fatalf("mkdir installed: %v", err)
	}
	writeVersionScript(t, targetBin, "v0.2.1")

	newBin := filepath.Join(tmp, "staged", fmt.Sprintf("kura_%s_%s", runtime.GOOS, runtime.GOARCH))
	if err := os.MkdirAll(filepath.Dir(newBin), 0o700); err != nil {
		t.Fatalf("mkdir staged: %v", err)
	}
	writeVersionScript(t, newBin, "v0.2.2")

	assetName := fmt.Sprintf("kura_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	archivePath := filepath.Join(tmp, assetName)
	createTarGzWithFile(t, archivePath, filepath.Base(newBin), newBin)

	archiveBytes, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	sumHex := sha256Hex(archiveBytes)
	sumsContent := fmt.Sprintf("%s  %s\n", sumHex, assetName)
	sumsPath := filepath.Join(tmp, "SHA256SUMS")
	if err := os.WriteFile(sumsPath, []byte(sumsContent), 0o600); err != nil {
		t.Fatalf("write SHA256SUMS: %v", err)
	}

	sigPath := filepath.Join(tmp, updater.ReleaseSignatureFileName)
	runCmd(t, signBin, "sign",
		"-in", sumsPath,
		"-out", sigPath,
		"-key-file", keyFile,
		"-context", "kura-release:v0.2.2:tai-kun/kura",
	)
	runCmd(t, signBin, "verify",
		"-in", sumsPath,
		"-sig", sigPath,
		"-pub", pubKey,
		"-version", "v0.2.2",
		"-repo", "tai-kun/kura",
	)
	sigBytes, err := os.ReadFile(sigPath)
	if err != nil {
		t.Fatalf("read sig: %v", err)
	}

	var (
		mu             sync.Mutex
		servedTag      = "v0.2.2"
		servedDraft    = false
		servedPre      = false
		servedSums     = []byte(sumsContent)
		servedSig      = sigBytes
		servedArchive  = archiveBytes
		truncateHeader = false
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tag := servedTag
		draft := servedDraft
		pre := servedPre
		sums := append([]byte(nil), servedSums...)
		sig := append([]byte(nil), servedSig...)
		arch := append([]byte(nil), servedArchive...)
		trunc := truncateHeader
		mu.Unlock()

		switch r.URL.Path {
		case "/repos/tai-kun/kura/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     tag,
				"html_url":     "https://github.com/tai-kun/kura/releases/tag/" + tag,
				"body":         "Release " + tag,
				"draft":        draft,
				"prerelease":   pre,
				"published_at": time.Now().UTC().Format(time.RFC3339),
				"assets": []map[string]any{
					{"name": assetName, "browser_download_url": srv.URL + "/dl/" + assetName, "size": len(arch)},
					{"name": "SHA256SUMS", "browser_download_url": srv.URL + "/dl/SHA256SUMS", "size": len(sums)},
					{"name": updater.ReleaseSignatureFileName, "browser_download_url": srv.URL + "/dl/" + updater.ReleaseSignatureFileName, "size": len(sig)},
				},
			})
		case "/dl/SHA256SUMS":
			_, _ = w.Write(sums)
		case "/dl/" + updater.ReleaseSignatureFileName:
			_, _ = w.Write(sig)
		case "/dl/" + assetName:
			if trunc {
				w.Header().Set("Content-Length", fmt.Sprintf("%d", len(arch)+1024))
				_, _ = w.Write(arch[:len(arch)/2])
				return
			}
			_, _ = w.Write(arch)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	newService := func(currentVer, key string, inst *replacingTestInstaller) (*wailsapp.UpdateService, *usecase.UpdateUseCase) {
		src := updater.NewGitHubReleaseSource("tai-kun", "kura", key)
		src.ConfigureTestEndpoint(srv.URL, srv.Client())
		cfg := &e2eConfigStore{cfg: domain.AppConfig{Updates: domain.UpdatesConfig{CheckEnabled: true}}}
		hist := &e2eHistoryStore{}
		uc := usecase.NewUpdateUseCase(cfg, hist, src, inst, nil, nil, nil, currentVer, targetBin)
		uc.SetUpgradeDir(filepath.Join(tmp, "upgrades"))
		return wailsapp.NewUpdateService(uc), uc
	}

	// 1. Regression check: v0.2.2-1-g90cf20a must NOT offer downgrade to v0.2.2
	svcPostTag, _ := newService("v0.2.2-1-g90cf20a", pubKey, &replacingTestInstaller{targetPath: targetBin})
	stPostTag, err := svcPostTag.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("CheckNow for post-tag build failed: %v", err)
	}
	if stPostTag.Available {
		t.Fatalf("expected v0.2.2-1-g90cf20a NOT to offer downgrade to v0.2.2")
	}
	if err := svcPostTag.ApplyUpgrade(context.Background()); domain.ErrorCode(err) != domain.ErrCodeNoUpdateAvailable {
		t.Fatalf("expected ErrCodeNoUpdateAvailable for v0.2.2-1-g90cf20a -> v0.2.2, got %v", err)
	}

	// 2. Regression check: v0.2.3 must NOT offer downgrade to v0.2.2
	svcNewer, _ := newService("v0.2.3", pubKey, &replacingTestInstaller{targetPath: targetBin})
	stNewer, err := svcNewer.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("CheckNow for v0.2.3 failed: %v", err)
	}
	if stNewer.Available {
		t.Fatalf("expected v0.2.3 NOT to offer downgrade to v0.2.2")
	}

	// 3. Unsigned local build must report CanSelfUpgrade=false and fail closed
	svcUnsigned, _ := newService("v0.2.1", "", &replacingTestInstaller{targetPath: targetBin})
	stUnsigned, err := svcUnsigned.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("CheckNow for unsigned build failed: %v", err)
	}
	if stUnsigned.CanSelfUpgrade {
		t.Fatalf("expected CanSelfUpgrade=false when releasePublicKey is empty")
	}
	if err := svcUnsigned.ApplyUpgrade(context.Background()); domain.ErrorCode(err) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected ErrCodeSignatureInvalid for unsigned build, got %v", err)
	}

	// 4. Tampered SHA256SUMS must be rejected with ErrCodeSignatureInvalid
	mu.Lock()
	servedSums = []byte(strings.Replace(sumsContent, sumHex[:4], "0000", 1))
	mu.Unlock()
	svcTamperSum, _ := newService("v0.2.1", pubKey, &replacingTestInstaller{targetPath: targetBin})
	if err := svcTamperSum.ApplyUpgrade(context.Background()); domain.ErrorCode(err) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected ErrCodeSignatureInvalid on tampered SHA256SUMS, got %v", err)
	}
	mu.Lock()
	servedSums = []byte(sumsContent)
	mu.Unlock()

	// 5. Tampered archive bytes must be rejected with ErrCodeChecksumMismatch
	tamperedArchive := append([]byte(nil), archiveBytes...)
	tamperedArchive[len(tamperedArchive)-1] ^= 0xff
	mu.Lock()
	servedArchive = tamperedArchive
	mu.Unlock()
	svcTamperArch, _ := newService("v0.2.1", pubKey, &replacingTestInstaller{targetPath: targetBin})
	if err := svcTamperArch.ApplyUpgrade(context.Background()); domain.ErrorCode(err) != domain.ErrCodeChecksumMismatch {
		t.Fatalf("expected ErrCodeChecksumMismatch on tampered archive, got %v", err)
	}
	mu.Lock()
	servedArchive = archiveBytes
	mu.Unlock()

	// 6. Partial/truncated download must be reported as ErrCodeIO, not checksum mismatch
	mu.Lock()
	truncateHeader = true
	mu.Unlock()
	svcTrunc, _ := newService("v0.2.1", pubKey, &replacingTestInstaller{targetPath: targetBin})
	if err := svcTrunc.ApplyUpgrade(context.Background()); domain.ErrorCode(err) != domain.ErrCodeIO {
		t.Fatalf("expected ErrCodeIO on truncated download, got %v", err)
	}
	mu.Lock()
	truncateHeader = false
	mu.Unlock()

	// 7. Full happy path: v0.2.1 -> v0.2.2 replaces targetBin on disk and invokes onRestart
	inst := &replacingTestInstaller{targetPath: targetBin}
	svcHappy, ucHappy := newService("v0.2.1", pubKey, inst)
	var restarted atomic.Bool
	ucHappy.SetOnRestart(func() { restarted.Store(true) })

	stHappy, err := svcHappy.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("CheckNow happy path failed: %v", err)
	}
	if !stHappy.Available || !stHappy.CanSelfUpgrade || stHappy.Release == nil || stHappy.Release.Version != "v0.2.2" {
		t.Fatalf("unexpected happy status: %+v", stHappy)
	}
	if err := svcHappy.ApplyUpgrade(context.Background()); err != nil {
		t.Fatalf("ApplyUpgrade happy path failed: %v", err)
	}
	out := strings.TrimSpace(runCmd(t, targetBin, "version"))
	if out != "kura v0.2.2" {
		t.Fatalf("expected replaced binary to report 'kura v0.2.2', got %q", out)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !restarted.Load() && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if !restarted.Load() {
		t.Fatalf("expected onRestart callback to be invoked after ApplyUpgrade")
	}

	// 8. SkipVersion and DisableChecks persistence
	svcPrefs, _ := newService("v0.2.1", pubKey, &replacingTestInstaller{targetPath: targetBin})
	if _, err := svcPrefs.CheckNow(context.Background()); err != nil {
		t.Fatalf("CheckNow before skip failed: %v", err)
	}
	if err := svcPrefs.SkipVersion(context.Background(), "v0.2.2"); err != nil {
		t.Fatalf("SkipVersion failed: %v", err)
	}
	stSkipped, err := svcPrefs.GetUpdateStatus(context.Background())
	if err != nil || stSkipped.Available || !stSkipped.Skipped {
		t.Fatalf("expected skipped update to hide availability, got %+v err=%v", stSkipped, err)
	}
	if err := svcPrefs.DisableChecks(context.Background()); err != nil {
		t.Fatalf("DisableChecks failed: %v", err)
	}
	stDisabled, err := svcPrefs.GetUpdateStatus(context.Background())
	if err != nil || stDisabled.CheckEnabled {
		t.Fatalf("expected CheckEnabled=false after DisableChecks, got %+v err=%v", stDisabled, err)
	}
}

func TestBinaryVersionE2E_LdflagsMatchesCLI(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("root kura binary build requires cached modernc.org/sqlite (runs in CI)")
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "kura-test")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	ldflags := "-X main.version=v9.8.7 -X main.commit=abc1234 -X main.buildDate=2026-12-06T00:00:00Z"
	buildGoBinary(t, bin, "../../..", ldflags)

	verOut := strings.TrimSpace(runCmd(t, bin, "version"))
	want := "kura v9.8.7 (commit=abc1234 built=2026-12-06T00:00:00Z)"
	if verOut != want {
		t.Fatalf("version output mismatch: got %q, want %q", verOut, want)
	}

	cmd := exec.Command(bin, "check-env", "--json")
	outBytes, _ := cmd.Output()
	var env struct {
		AppVersion string `json:"appVersion"`
	}
	if err := json.Unmarshal(outBytes, &env); err != nil {
		t.Fatalf("parse check-env --json failed: %v (raw=%q)", err, string(outBytes))
	}
	if env.AppVersion != "v9.8.7" {
		t.Fatalf("expected check-env appVersion=v9.8.7, got %q", env.AppVersion)
	}
}

func buildGoBinary(t *testing.T, outPath, pkgPath, ldflags string) {
	t.Helper()
	args := []string{"build", "-tags", "headless"}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	args = append(args, "-o", outPath, pkgPath)
	cmd := exec.Command("go", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %v failed: %v\n%s", args, err, string(out))
	}
}

func runCmd(t *testing.T, bin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", bin, args, err, string(out))
	}
	return string(out)
}

func writeVersionScript(t *testing.T, path, ver string) {
	t.Helper()
	script := fmt.Sprintf("#!/bin/sh\necho \"kura %s\"\n", ver)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write script %s: %v", path, err)
	}
}

func createTarGzWithFile(t *testing.T, dstArchive, entryName, srcFile string) {
	t.Helper()
	data, err := os.ReadFile(srcFile)
	if err != nil {
		t.Fatalf("read %s: %v", srcFile, err)
	}
	f, err := os.Create(dstArchive)
	if err != nil {
		t.Fatalf("create %s: %v", dstArchive, err)
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{
		Name:     entryName,
		Mode:     0o755,
		Size:     int64(len(data)),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatalf("write tar body: %v", err)
	}
	_ = tw.Close()
	_ = gz.Close()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type replacingTestInstaller struct {
	targetPath string
}

func (r *replacingTestInstaller) Mode() domain.InstallMode { return domain.InstallModeUserBinary }

func (r *replacingTestInstaller) ApplyAndRestart(_ context.Context, verifiedPackagePath string) error {
	data, err := os.ReadFile(verifiedPackagePath)
	if err != nil {
		return err
	}
	tmpPath := r.targetPath + ".new"
	if err := os.WriteFile(tmpPath, data, 0o755); err != nil {
		return err
	}
	return os.Rename(tmpPath, r.targetPath)
}

type e2eConfigStore struct {
	mu  sync.Mutex
	cfg domain.AppConfig
}

func (s *e2eConfigStore) Load(_ context.Context) (domain.AppConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg, nil
}

func (s *e2eConfigStore) Save(_ context.Context, cfg domain.AppConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	return nil
}

func (s *e2eConfigStore) ConfigPath() string { return "/tmp/e2e-config.toml" }

type e2eHistoryStore struct {
	mu    sync.Mutex
	cache *domain.UpdateCacheRecord
}

func (h *e2eHistoryStore) RecordRun(_ context.Context, _ domain.RunRecord) error { return nil }
func (h *e2eHistoryStore) QueryRuns(_ context.Context, _ domain.RunFilter) ([]domain.RunRecord, error) {
	return nil, nil
}
func (h *e2eHistoryStore) DeleteRuns(_ context.Context, _ []string) (int, error) {
	return 0, nil
}
func (h *e2eHistoryStore) GetCursor(_ context.Context, _ string) (string, error) { return "", nil }
func (h *e2eHistoryStore) SetCursor(_ context.Context, _, _ string) error        { return nil }
func (h *e2eHistoryStore) GetUpdateCache(_ context.Context) (*domain.UpdateCacheRecord, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cache == nil {
		return nil, nil
	}
	cp := *h.cache
	return &cp, nil
}
func (h *e2eHistoryStore) SetUpdateCache(_ context.Context, rec domain.UpdateCacheRecord) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	cp := rec
	h.cache = &cp
	return nil
}
