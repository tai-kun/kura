package usecase

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

const (
	maxUpgradeExtractBytes = 256 * 1024 * 1024
	staleUpgradeDirTTL     = 24 * time.Hour
)

type verifiableReleaseSource interface {
	CanVerify() bool
}

// ActiveGuardProvider reports active backup jobs and FUSE mounts that block in-place upgrades.
type ActiveGuardProvider interface {
	ActiveJobCount() int
	ActiveMountCount() int
}

// UpdateUseCase handles 24h-cached update checks, version skipping, guarded verified upgrades, and post-upgrade sync.
type UpdateUseCase struct {
	configStore port.ConfigStore
	history     port.HistoryStore
	source      port.ReleaseSource
	installer   port.AppInstaller
	scheduler   port.Scheduler
	events      port.EventSink
	guards      ActiveGuardProvider
	appVersion  string
	binaryPath  string
	upgradeDir  string
	onRestart   func()
	upgrading   atomic.Bool
	nowFn       func() time.Time
}

// NewUpdateUseCase creates an UpdateUseCase.
func NewUpdateUseCase(
	configStore port.ConfigStore,
	history port.HistoryStore,
	source port.ReleaseSource,
	installer port.AppInstaller,
	scheduler port.Scheduler,
	events port.EventSink,
	guards ActiveGuardProvider,
	appVersion string,
	binaryPath string,
) *UpdateUseCase {
	return &UpdateUseCase{
		configStore: configStore,
		history:     history,
		source:      source,
		installer:   installer,
		scheduler:   scheduler,
		events:      events,
		guards:      guards,
		appVersion:  appVersion,
		binaryPath:  binaryPath,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

// SetUpgradeDir configures the user-private 0700 directory for staging verified upgrade packages.
func (u *UpdateUseCase) SetUpgradeDir(dir string) {
	u.upgradeDir = strings.TrimSpace(dir)
}

// SetOnRestart registers a shutdown callback invoked shortly after a new binary is launched.
func (u *UpdateUseCase) SetOnRestart(fn func()) {
	u.onRestart = fn
}

func (u *UpdateUseCase) canSelfUpgrade() bool {
	if u.source == nil || u.installer == nil {
		return false
	}
	if vs, ok := u.source.(verifiableReleaseSource); ok {
		return vs.CanVerify()
	}
	return true
}

// GetStatus returns current update status using the 24h SQLite cache without forcing a network request.
func (u *UpdateUseCase) GetStatus(ctx context.Context) (domain.UpdateStatus, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.UpdateStatus{}, err
	}
	status := domain.UpdateStatus{
		CurrentVersion: u.appVersion,
		CheckEnabled:   cfg.Updates.CheckEnabled,
		CanSelfUpgrade: u.canSelfUpgrade(),
	}
	if u.installer != nil {
		status.InstallMode = u.installer.Mode()
	}

	if u.history != nil {
		cached, err := u.history.GetUpdateCache(ctx)
		if err == nil && cached != nil {
			checked := cached.CheckedAt
			status.CheckedAt = &checked
			rel := domain.ReleaseInfo{
				Version:      cached.LatestVersion,
				ReleaseURL:   cached.ReleaseURL,
				ReleaseNotes: cached.ReleaseNotes,
				Assets:       cached.Assets,
			}
			status.Release = &rel
			status.Skipped = cfg.Updates.SkippedVersion != "" && normalizeVersion(cfg.Updates.SkippedVersion) == normalizeVersion(cached.LatestVersion)
			status.Available = isNewerVersion(cached.LatestVersion, u.appVersion) && !status.Skipped
		}
	}
	return status, nil
}

// CheckUpdate checks for newer releases (respecting 24h cache unless force == true).
func (u *UpdateUseCase) CheckUpdate(ctx context.Context, force bool) (domain.UpdateStatus, error) {
	return u.checkUpdate(ctx, force, false)
}

// CheckUpdateOnStartup checks for newer releases on every app startup when automatic checks are enabled.
func (u *UpdateUseCase) CheckUpdateOnStartup(ctx context.Context) (domain.UpdateStatus, error) {
	return u.checkUpdate(ctx, false, true)
}

func (u *UpdateUseCase) checkUpdate(ctx context.Context, force, bypassCache bool) (domain.UpdateStatus, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.UpdateStatus{}, err
	}
	if !force && !cfg.Updates.CheckEnabled {
		return u.GetStatus(ctx)
	}

	ttlHours := cfg.Updates.CheckIntervalHours
	if ttlHours <= 0 {
		ttlHours = 24
	}
	ttl := time.Duration(ttlHours) * time.Hour

	if !force && !bypassCache && u.history != nil {
		if cached, err := u.history.GetUpdateCache(ctx); err == nil && cached != nil {
			if u.nowFn().Sub(cached.CheckedAt) < ttl {
				return u.GetStatus(ctx)
			}
		}
	}

	if u.source == nil {
		return u.GetStatus(ctx)
	}

	rel, err := u.source.Latest(ctx)
	if err != nil {
		if !force {
			// Graceful degradation: offline or open circuit breaker falls back to cached status on startup.
			return u.GetStatus(ctx)
		}
		return domain.UpdateStatus{}, err
	}

	now := u.nowFn()
	if u.history != nil {
		_ = u.history.SetUpdateCache(ctx, domain.UpdateCacheRecord{
			LatestVersion: rel.Version,
			ReleaseURL:    rel.ReleaseURL,
			ReleaseNotes:  rel.ReleaseNotes,
			Assets:        rel.Assets,
			CheckedAt:     now,
		})
	}

	status, err := u.GetStatus(ctx)
	if err != nil {
		return domain.UpdateStatus{}, err
	}
	if status.Available && u.events != nil {
		u.events.EmitUpdateAvailable(rel)
	}
	return status, nil
}

// SkipVersion persists a version to ignore in update notifications.
func (u *UpdateUseCase) SkipVersion(ctx context.Context, version string) error {
	trimmed := strings.TrimSpace(version)
	if trimmed != "" {
		if _, ok := parseSemverStrict(trimmed); !ok {
			return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"detail": "invalid version format",
			})
		}
	}
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	cfg.Updates.SkippedVersion = trimmed
	return u.configStore.Save(ctx, cfg)
}

// DisableChecks turns off automatic startup update checks.
func (u *UpdateUseCase) DisableChecks(ctx context.Context) error {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	cfg.Updates.CheckEnabled = false
	return u.configStore.Save(ctx, cfg)
}

func (u *UpdateUseCase) checkActiveGuards() error {
	if u.guards == nil {
		return nil
	}
	if u.guards.ActiveJobCount() > 0 {
		return domain.NewCodedError(domain.ErrCodeUpgradeBlockedJob, nil)
	}
	if u.guards.ActiveMountCount() > 0 {
		return domain.NewCodedError(domain.ErrCodeUpgradeBlockedMount, nil)
	}
	return nil
}

// ApplyUpgrade enforces active job/mount guards, downloads + verifies the artifact, and applies the upgrade.
func (u *UpdateUseCase) ApplyUpgrade(ctx context.Context) error {
	if !u.upgrading.CompareAndSwap(false, true) {
		return domain.NewCodedError(domain.ErrCodeUpgradeBlockedJob, nil)
	}
	defer u.upgrading.Store(false)

	if err := u.checkActiveGuards(); err != nil {
		return err
	}

	if u.source == nil || u.installer == nil {
		return domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
	}

	var release domain.ReleaseInfo
	if fresh, err := u.source.Latest(ctx); err == nil && fresh.Version != "" {
		release = fresh
		if u.history != nil {
			_ = u.history.SetUpdateCache(ctx, domain.UpdateCacheRecord{
				LatestVersion: fresh.Version,
				ReleaseURL:    fresh.ReleaseURL,
				ReleaseNotes:  fresh.ReleaseNotes,
				Assets:        fresh.Assets,
				CheckedAt:     u.nowFn(),
			})
		}
	} else {
		status, serr := u.GetStatus(ctx)
		if serr != nil {
			return serr
		}
		if status.Release == nil {
			return domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
		}
		release = *status.Release
	}

	if !isNewerVersion(release.Version, u.appVersion) {
		return domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
	}

	baseDir, err := u.resolveUpgradeBaseDir()
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	tmpDir, err := os.MkdirTemp(baseDir, "kura-upgrade-*")
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		_ = os.RemoveAll(tmpDir)
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	ext := selectAllowedPackageExt(release.Assets, runtime.GOOS, runtime.GOARCH)
	dstPath := filepath.Join(tmpDir, "kura-package"+ext)

	if err := u.source.DownloadVerified(ctx, release, dstPath, func(downloaded, total int64) {
		if u.events != nil {
			pct := 0.0
			if total > 0 {
				pct = float64(downloaded) / float64(total) * 100
			}
			u.events.EmitUpdateProgress(domain.UpdateProgress{
				Stage:      "downloading",
				Percent:    pct,
				Downloaded: downloaded,
				Total:      total,
			})
		}
	}); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}

	installTarget := dstPath
	if ext == ".tar.gz" || ext == ".zip" {
		extractDir := filepath.Join(tmpDir, "extracted")
		extracted, extractErr := extractUpgradeBinary(dstPath, ext, extractDir, runtime.GOOS, runtime.GOARCH)
		if extractErr != nil {
			_ = os.RemoveAll(tmpDir)
			return domain.WrapCodedError(domain.ErrCodeIO, extractErr, map[string]any{"detail": extractErr.Error()})
		}
		installTarget = extracted
	}

	if err := u.checkActiveGuards(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}

	if u.events != nil {
		u.events.EmitUpdateProgress(domain.UpdateProgress{Stage: "installing", Percent: 100})
	}
	if err := u.installer.ApplyAndRestart(ctx, installTarget); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	if ext != ".dmg" && ext != ".exe" {
		_ = os.RemoveAll(tmpDir)
	}
	if u.onRestart != nil {
		cb := u.onRestart
		time.AfterFunc(250*time.Millisecond, cb)
	}
	return nil
}

func extractUpgradeBinary(archivePath, ext, extractDir, goos, goarch string) (string, error) {
	if err := os.MkdirAll(extractDir, 0o700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(extractDir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	switch ext {
	case ".tar.gz":
		return extractTarGzBinary(archivePath, root, extractDir, goos, goarch)
	case ".zip":
		return extractZipBinary(archivePath, root, extractDir, goos, goarch)
	default:
		return "", fmt.Errorf("unsupported archive extension %q", ext)
	}
}

func isExpectedBinaryEntry(name, goos, goarch string) (string, bool) {
	cleaned := path.Clean(strings.ReplaceAll(name, "\\", "/"))
	if strings.HasPrefix(cleaned, "/") || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	base := path.Base(cleaned)
	lower := strings.ToLower(base)
	suffix := ""
	if goos == "windows" {
		suffix = ".exe"
	}
	expectedSimple := "kura" + suffix
	expectedArch := fmt.Sprintf("kura_%s_%s%s", strings.ToLower(goos), strings.ToLower(goarch), suffix)
	if lower == expectedSimple || lower == expectedArch {
		return base, true
	}
	return "", false
}

func validateArchiveEntryPath(raw string) error {
	slash := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(slash, "/") || strings.Contains(slash, "\x00") {
		return fmt.Errorf("archive entry has invalid path %q", raw)
	}
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return fmt.Errorf("archive entry contains path traversal %q", raw)
		}
	}
	return nil
}

func extractTarGzBinary(archivePath string, root *os.Root, extractDir, goos, goarch string) (string, error) {
	f, err := os.Open(archivePath) //nolint:gosec // verified temporary download in 0700 upgrade staging dir
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var extractedPath string
	var totalBytes int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if err := validateArchiveEntryPath(hdr.Name); err != nil {
			return "", err
		}
		switch hdr.Typeflag {
		case tar.TypeDir, tar.TypeXHeader, tar.TypeXGlobalHeader:
			continue
		case tar.TypeReg:
		default:
			return "", fmt.Errorf("disallowed tar entry type %d for %q", hdr.Typeflag, hdr.Name)
		}
		baseName, ok := isExpectedBinaryEntry(hdr.Name, goos, goarch)
		if !ok {
			continue
		}
		if extractedPath != "" {
			return "", fmt.Errorf("archive contains multiple candidate binaries")
		}
		n, err := writeConfinedBinary(root, baseName, tr, maxUpgradeExtractBytes-totalBytes)
		if err != nil {
			return "", err
		}
		totalBytes += n
		extractedPath = filepath.Join(extractDir, baseName)
	}
	if extractedPath == "" {
		return "", fmt.Errorf("no expected kura binary found in tar.gz archive")
	}
	return extractedPath, nil
}

func extractZipBinary(archivePath string, root *os.Root, extractDir, goos, goarch string) (string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = zr.Close() }()

	var extractedPath string
	var totalBytes int64
	for _, zf := range zr.File {
		if err := validateArchiveEntryPath(zf.Name); err != nil {
			return "", err
		}
		mode := zf.Mode()
		if mode.IsDir() {
			continue
		}
		if mode&os.ModeSymlink != 0 || (mode&os.ModeType != 0) {
			return "", fmt.Errorf("disallowed non-regular zip entry %q", zf.Name)
		}
		baseName, ok := isExpectedBinaryEntry(zf.Name, goos, goarch)
		if !ok {
			continue
		}
		if extractedPath != "" {
			return "", fmt.Errorf("archive contains multiple candidate binaries")
		}
		rc, err := zf.Open()
		if err != nil {
			return "", err
		}
		n, writeErr := writeConfinedBinary(root, baseName, rc, maxUpgradeExtractBytes-totalBytes)
		_ = rc.Close()
		if writeErr != nil {
			return "", writeErr
		}
		totalBytes += n
		extractedPath = filepath.Join(extractDir, baseName)
	}
	if extractedPath == "" {
		return "", fmt.Errorf("no expected kura binary found in zip archive")
	}
	return extractedPath, nil
}

func writeConfinedBinary(root *os.Root, name string, r io.Reader, limit int64) (int64, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("extracted archive exceeded maximum size of %d bytes", maxUpgradeExtractBytes)
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return 0, err
	}
	defer func() { _ = out.Close() }()

	n, err := io.Copy(out, io.LimitReader(r, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, fmt.Errorf("extracted archive exceeded maximum size of %d bytes", maxUpgradeExtractBytes)
	}
	if err := out.Sync(); err != nil {
		return n, err
	}
	if err := out.Close(); err != nil {
		return n, err
	}
	return n, nil
}

func (u *UpdateUseCase) resolveUpgradeBaseDir() (string, error) {
	base := u.upgradeDir
	if base == "" {
		if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
			base = filepath.Join(cacheDir, "kura", "upgrades")
		} else {
			base = filepath.Join(os.TempDir(), "kura-upgrades")
		}
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	return base, nil
}

func selectAllowedPackageExt(assets []domain.ReleaseAsset, goos, goarch string) string {
	osLower := strings.ToLower(goos)
	archLower := strings.ToLower(goarch)
	preferred := preferredExtensionsForOS(osLower)
	matched := make(map[string]int)
	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		if lower == "sha256sums" || strings.HasSuffix(lower, ".minisig") ||
			strings.HasSuffix(lower, ".sig") || strings.HasSuffix(lower, ".sbom") ||
			strings.HasSuffix(lower, ".sha256") {
			continue
		}
		for _, ext := range preferred {
			if !strings.HasSuffix(lower, ext) {
				continue
			}
			stem := strings.TrimSuffix(lower, ext)
			tokens := strings.FieldsFunc(stem, func(r rune) bool { return r == '_' || r == '-' })
			hasOS, hasArch := false, false
			for _, tok := range tokens {
				if tok == osLower {
					hasOS = true
				}
				if tok == archLower {
					hasArch = true
				}
			}
			if hasOS && hasArch {
				matched[ext]++
			}
			break
		}
	}
	for _, ext := range preferred {
		if matched[ext] == 1 {
			return ext
		}
		if matched[ext] > 1 {
			return ""
		}
	}
	return ""
}

func preferredExtensionsForOS(osLower string) []string {
	switch osLower {
	case "windows":
		return []string{".zip", ".exe"}
	case "darwin":
		return []string{".tar.gz", ".dmg"}
	default:
		return []string{".tar.gz", ".appimage", ".deb"}
	}
}

// RunPostUpgradeHook resynchronizes OS scheduler timers once after an application version change.
func (u *UpdateUseCase) RunPostUpgradeHook(ctx context.Context) error {
	u.cleanupStaleUpgradeDirs()
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}
	if normalizeVersion(cfg.General.LastSyncedAppVersion) == normalizeVersion(u.appVersion) {
		return nil
	}
	if u.scheduler != nil {
		if err := u.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, u.binaryPath)); err != nil {
			return err
		}
	}
	cfg.General.LastSyncedAppVersion = u.appVersion
	return u.configStore.Save(ctx, cfg)
}

func (u *UpdateUseCase) cleanupStaleUpgradeDirs() {
	base, err := u.resolveUpgradeBaseDir()
	if err != nil {
		return
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	cutoff := u.nowFn().Add(-staleUpgradeDirTTL)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "kura-upgrade-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(base, entry.Name()))
		}
	}
}

func normalizeVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

type semver struct {
	major        int
	minor        int
	patch        int
	prerelease   []string
	commitsAhead int
	dirty        bool
}

func parseSemverStrict(v string) (semver, bool) {
	v = normalizeVersion(v)
	if v == "" {
		return semver{}, false
	}
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		buildPart := v[idx+1:]
		if !isValidDotIdentifiers(buildPart, false) {
			return semver{}, false
		}
		v = v[:idx]
	}

	var dirty bool
	var commitsAhead int
	if strings.HasSuffix(v, "-dirty") {
		dirty = true
		v = strings.TrimSuffix(v, "-dirty")
	}
	if base, ahead, ok := splitGitDescribeSuffix(v); ok {
		v = base
		commitsAhead = ahead
	}

	var pre []string
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		prePart := v[idx+1:]
		v = v[:idx]
		if !isValidDotIdentifiers(prePart, true) {
			return semver{}, false
		}
		pre = strings.Split(prePart, ".")
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	major, ok1 := parseStrictSemverUint(parts[0])
	minor, ok2 := parseStrictSemverUint(parts[1])
	patch, ok3 := parseStrictSemverUint(parts[2])
	if !ok1 || !ok2 || !ok3 {
		return semver{}, false
	}
	return semver{
		major:        major,
		minor:        minor,
		patch:        patch,
		prerelease:   pre,
		commitsAhead: commitsAhead,
		dirty:        dirty,
	}, true
}

func splitGitDescribeSuffix(v string) (base string, ahead int, ok bool) {
	gIdx := strings.LastIndex(v, "-g")
	if gIdx <= 0 {
		return "", 0, false
	}
	hash := v[gIdx+2:]
	if len(hash) < 7 || !isLowerHex(hash) {
		return "", 0, false
	}
	prefix := v[:gIdx]
	nIdx := strings.LastIndexByte(prefix, '-')
	if nIdx <= 0 {
		return "", 0, false
	}
	countStr := prefix[nIdx+1:]
	n, valid := parseStrictSemverUint(countStr)
	if !valid || n <= 0 {
		return "", 0, false
	}
	return prefix[:nIdx], n, true
}

func isLowerHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isHex := c >= 'a' && c <= 'f'
		if !isDigit && !isHex {
			return false
		}
	}
	return true
}

func isASCIIUint(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseStrictSemverUint(s string) (int, bool) {
	if !isASCIIUint(s) {
		return 0, false
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func isValidDotIdentifiers(part string, disallowNumericLeadingZero bool) bool {
	if part == "" {
		return false
	}
	for _, id := range strings.Split(part, ".") {
		if id == "" {
			return false
		}
		allDigits := true
		for i := 0; i < len(id); i++ {
			c := id[i]
			isDigit := c >= '0' && c <= '9'
			isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
			if !isDigit && !isAlpha && c != '-' {
				return false
			}
			if !isDigit {
				allDigits = false
			}
		}
		if disallowNumericLeadingZero && allDigits && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

func isNewerVersion(candidate, current string) bool {
	c, okC := parseSemverStrict(candidate)
	cur, okCur := parseSemverStrict(current)
	if !okC || !okCur {
		return false
	}
	if c.commitsAhead > 0 || c.dirty {
		return false
	}
	// Do not auto-upgrade a stable release (or post-release dev build of a stable tag) to a pre-release candidate.
	if len(cur.prerelease) == 0 && len(c.prerelease) > 0 {
		return false
	}
	if c.major != cur.major {
		return c.major > cur.major
	}
	if c.minor != cur.minor {
		return c.minor > cur.minor
	}
	if c.patch != cur.patch {
		return c.patch > cur.patch
	}
	// SemVer 2.0.0: a normal version has higher precedence than a pre-release version.
	if len(c.prerelease) == 0 && len(cur.prerelease) == 0 {
		return false
	}
	if len(c.prerelease) == 0 {
		return true
	}
	if len(cur.prerelease) == 0 {
		return false
	}
	return comparePrerelease(c.prerelease, cur.prerelease) > 0
}

func comparePrerelease(a, b []string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] == b[i] {
			continue
		}
		numA := isASCIIUint(a[i])
		numB := isASCIIUint(b[i])
		switch {
		case numA && numB:
			if len(a[i]) != len(b[i]) {
				if len(a[i]) < len(b[i]) {
					return -1
				}
				return 1
			}
			if a[i] < b[i] {
				return -1
			}
			return 1
		case numA:
			return -1
		case numB:
			return 1
		default:
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}
