package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/resilience"
)

const (
	maxRedirects     = 5
	maxDownloadBytes = 256 * 1024 * 1024
	maxMetadataBytes = 4 * 1024 * 1024
	metadataTimeout  = 20 * time.Second
	downloadTimeout  = 10 * time.Minute
	githubAPIVersion = "2022-11-28"
)

var allowedGitHubHosts = map[string]bool{
	"api.github.com":                        true,
	"github.com":                            true,
	"objects.githubusercontent.com":         true,
	"release-assets.githubusercontent.com":  true,
	"github-releases.githubusercontent.com": true,
}

var allowedAssetExtensions = []string{
	".tar.gz",
	".zip",
	".deb",
	".dmg",
	".exe",
	".appimage",
}

// GitHubReleaseSource fetches releases from GitHub and enforces SHA256SUMS + ML-DSA-87 dual verification.
type GitHubReleaseSource struct {
	owner                 string
	repo                  string
	publicKey             string
	apiBaseURL            string
	httpClient            *http.Client
	breaker               *resilience.CircuitBreaker
	allowInsecureTestURLs bool
}

// NewGitHubReleaseSource creates a GitHubReleaseSource for owner/repo verified against publicKey.
func NewGitHubReleaseSource(owner, repo, publicKey string) *GitHubReleaseSource {
	src := &GitHubReleaseSource{
		owner:      owner,
		repo:       repo,
		publicKey:  publicKey,
		apiBaseURL: "https://api.github.com",
		breaker:    resilience.NewCircuitBreaker(3, time.Minute),
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS13,
	}
	transport.ResponseHeaderTimeout = 30 * time.Second
	src.httpClient = &http.Client{
		Timeout:   downloadTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("too many redirects")
			}
			return src.validateURL(req.URL.String())
		},
	}
	return src
}

// ConfigureTestEndpoint redirects API calls to a local test server; panics outside `go test`.
func (s *GitHubReleaseSource) ConfigureTestEndpoint(apiBaseURL string, client *http.Client) {
	if !testing.Testing() {
		panic("ConfigureTestEndpoint is only permitted in go test")
	}
	s.apiBaseURL = strings.TrimRight(apiBaseURL, "/")
	s.allowInsecureTestURLs = true
	if client != nil {
		s.httpClient = client
	}
}

// CanVerify reports whether a valid ML-DSA-87 release verification key is embedded.
func (s *GitHubReleaseSource) CanVerify() bool {
	if strings.TrimSpace(s.publicKey) == "" {
		return false
	}
	_, err := ParseReleasePublicKey(s.publicKey)
	return err == nil
}

type ghReleaseResponse struct {
	TagName     string    `json:"tag_name"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

func isBreakerFailure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	switch domain.ErrorCode(err) {
	case domain.ErrCodeNoUpdateAvailable, domain.ErrCodeSignatureInvalid, domain.ErrCodeChecksumMismatch, domain.ErrCodeCanceled:
		return false
	default:
		return true
	}
}

func (s *GitHubReleaseSource) validateURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid release URL: %w", err)
	}
	if u.User != nil {
		return fmt.Errorf("release URL must not contain userinfo")
	}
	if s.allowInsecureTestURLs {
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
		}
		return nil
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("release URL must use HTTPS")
	}
	if port := u.Port(); port != "" && port != "443" {
		return fmt.Errorf("release URL must use standard HTTPS port 443")
	}
	host := strings.ToLower(u.Hostname())
	if !allowedGitHubHosts[host] {
		return fmt.Errorf("release URL host %q is not in GitHub allowlist", host)
	}
	return nil
}

// Latest fetches the latest GitHub release metadata.
func (s *GitHubReleaseSource) Latest(ctx context.Context) (domain.ReleaseInfo, error) {
	var out domain.ReleaseInfo
	err := s.breaker.ExecuteClassified(func() error {
		var callErr error
		out, callErr = s.fetchLatest(ctx)
		return callErr
	}, isBreakerFailure)
	return out, err
}

func (s *GitHubReleaseSource) fetchLatest(ctx context.Context) (domain.ReleaseInfo, error) {
	reqCtx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()

	reqURL := fmt.Sprintf(
		"%s/repos/%s/%s/releases/latest",
		strings.TrimRight(s.apiBaseURL, "/"),
		url.PathEscape(s.owner),
		url.PathEscape(s.repo),
	)
	if err := s.validateURL(reqURL); err != nil {
		return domain.ReleaseInfo{}, err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, reqURL, nil)
	if err != nil {
		return domain.ReleaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	req.Header.Set("User-Agent", "Kura-Updater")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return domain.ReleaseInfo{}, err
	}
	if resp == nil {
		return domain.ReleaseInfo{}, fmt.Errorf("empty HTTP response from GitHub releases API")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return domain.ReleaseInfo{}, fmt.Errorf("github releases API returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBytes+1))
	if err != nil {
		return domain.ReleaseInfo{}, err
	}
	if len(body) > maxMetadataBytes {
		return domain.ReleaseInfo{}, fmt.Errorf("github releases metadata exceeded %d bytes limit", maxMetadataBytes)
	}

	var payload ghReleaseResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return domain.ReleaseInfo{}, err
	}
	if payload.Draft || payload.Prerelease {
		return domain.ReleaseInfo{}, domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
	}

	assets := make([]domain.ReleaseAsset, 0, len(payload.Assets))
	for _, a := range payload.Assets {
		assets = append(assets, domain.ReleaseAsset{
			Name:        a.Name,
			DownloadURL: a.BrowserDownloadURL,
			Size:        a.Size,
		})
	}

	return domain.ReleaseInfo{
		Version:      payload.TagName,
		ReleaseURL:   payload.HTMLURL,
		ReleaseNotes: payload.Body,
		PublishedAt:  payload.PublishedAt,
		Assets:       assets,
	}, nil
}

// DownloadVerified downloads the platform asset and verifies both SHA256SUMS.mldsa87.sig and SHA256SUMS.
func (s *GitHubReleaseSource) DownloadVerified(
	ctx context.Context,
	release domain.ReleaseInfo,
	dstPath string,
	onProgress func(downloaded, total int64),
) error {
	if !s.CanVerify() {
		return domain.NewCodedError(domain.ErrCodeSignatureInvalid, nil)
	}
	sumsAsset, ok := findAssetByName(release.Assets, "SHA256SUMS")
	if !ok {
		return domain.NewCodedError(domain.ErrCodeChecksumMismatch, nil)
	}
	sigAsset, ok := findAssetByName(release.Assets, ReleaseSignatureFileName)
	if !ok {
		return domain.NewCodedError(domain.ErrCodeSignatureInvalid, nil)
	}
	pkgAsset, ok := selectPlatformAsset(release.Assets, runtime.GOOS, runtime.GOARCH)
	if !ok {
		return domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
	}

	var sumsBytes []byte
	if err := s.breaker.ExecuteClassified(func() error {
		var callErr error
		sumsBytes, callErr = s.downloadBytes(ctx, sumsAsset.DownloadURL)
		return callErr
	}, isBreakerFailure); err != nil {
		return err
	}

	var sigBytes []byte
	if err := s.breaker.ExecuteClassified(func() error {
		var callErr error
		sigBytes, callErr = s.downloadBytes(ctx, sigAsset.DownloadURL)
		return callErr
	}, isBreakerFailure); err != nil {
		return err
	}

	if err := VerifyReleaseSignature(s.publicKey, sumsBytes, sigBytes, release.Version, s.owner+"/"+s.repo); err != nil {
		return err
	}

	expectedHash, ok := lookupChecksum(sumsBytes, pkgAsset.Name)
	if !ok {
		return domain.NewCodedError(domain.ErrCodeChecksumMismatch, nil)
	}

	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return domain.IOError(err, err.Error())
	}

	var tmpPath, actualHash string
	if err := s.breaker.ExecuteClassified(func() error {
		var callErr error
		tmpPath, actualHash, callErr = s.downloadFileWithHash(ctx, pkgAsset.DownloadURL, dstDir, pkgAsset.Size, onProgress)
		return callErr
	}, isBreakerFailure); err != nil {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
		return err
	}

	if subtle.ConstantTimeCompare([]byte(strings.ToLower(actualHash)), []byte(strings.ToLower(expectedHash))) != 1 {
		_ = os.Remove(tmpPath)
		return domain.NewCodedError(domain.ErrCodeChecksumMismatch, nil)
	}

	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return domain.IOError(err, err.Error())
	}
	if d, err := os.Open(dstDir); err == nil { //nolint:gosec // parent directory of verified upgrade download
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func (s *GitHubReleaseSource) downloadBytes(ctx context.Context, rawURL string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()

	if err := s.validateURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Kura-Updater")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, fmt.Errorf("empty HTTP response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s returned status %d", rawURL, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxMetadataBytes {
		return nil, fmt.Errorf("metadata download exceeded %d bytes limit", maxMetadataBytes)
	}
	return data, nil
}

func (s *GitHubReleaseSource) downloadFileWithHash(
	ctx context.Context,
	rawURL, dstDir string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, string, error) {
	if err := s.validateURL(rawURL); err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Kura-Updater")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", "", err
	}
	if resp == nil {
		return "", "", fmt.Errorf("empty HTTP response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("download %s returned status %d", rawURL, resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadBytes {
		return "", "", fmt.Errorf("release asset size %d exceeds maximum %d bytes", resp.ContentLength, maxDownloadBytes)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}

	f, err := os.CreateTemp(dstDir, ".kura-download-*")
	if err != nil {
		return "", "", err
	}
	tmpPath := f.Name()
	defer func() { _ = f.Close() }()
	if err := f.Chmod(0o600); err != nil {
		return tmpPath, "", err
	}

	limitedBody := io.LimitReader(resp.Body, maxDownloadBytes+1)
	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var downloaded int64
	for {
		n, readErr := limitedBody.Read(buf)
		if n > 0 {
			downloaded += int64(n)
			if downloaded > maxDownloadBytes {
				return tmpPath, "", fmt.Errorf("release asset download exceeded %d bytes limit", maxDownloadBytes)
			}
			if _, err := f.Write(buf[:n]); err != nil {
				return tmpPath, "", err
			}
			_, _ = hasher.Write(buf[:n])
			if onProgress != nil {
				onProgress(downloaded, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return tmpPath, "", domain.IOError(readErr, readErr.Error())
		}
	}

	if resp.ContentLength > 0 && downloaded != resp.ContentLength {
		return tmpPath, "", domain.IOError(
			fmt.Errorf("incomplete download: got %d bytes, expected %d", downloaded, resp.ContentLength),
			"incomplete download",
		)
	}

	if err := f.Sync(); err != nil {
		return tmpPath, "", err
	}
	if err := f.Close(); err != nil {
		return tmpPath, "", err
	}
	return tmpPath, hex.EncodeToString(hasher.Sum(nil)), nil
}

func findAssetByName(assets []domain.ReleaseAsset, name string) (domain.ReleaseAsset, bool) {
	for _, a := range assets {
		if a.Name == name {
			return a, true
		}
	}
	return domain.ReleaseAsset{}, false
}

func selectPlatformAsset(assets []domain.ReleaseAsset, goos, goarch string) (domain.ReleaseAsset, bool) {
	osLower := strings.ToLower(goos)
	archLower := strings.ToLower(goarch)
	preferred := preferredExtensionsForOS(osLower)
	byExt := make(map[string][]domain.ReleaseAsset)
	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		if lower == "sha256sums" || strings.HasSuffix(lower, ".minisig") ||
			strings.HasSuffix(lower, ".sig") || strings.HasSuffix(lower, ".sbom") ||
			strings.HasSuffix(lower, ".sha256") {
			continue
		}
		ext := matchedAllowedExtension(lower)
		if ext == "" {
			continue
		}
		stem := strings.TrimSuffix(lower, ext)
		if matchesPlatformTokens(stem, osLower, archLower) {
			byExt[ext] = append(byExt[ext], a)
		}
	}
	for _, ext := range preferred {
		matches := byExt[ext]
		if len(matches) == 1 {
			return matches[0], true
		}
		if len(matches) > 1 {
			return domain.ReleaseAsset{}, false
		}
	}
	return domain.ReleaseAsset{}, false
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

func matchedAllowedExtension(lowerName string) string {
	for _, ext := range allowedAssetExtensions {
		if strings.HasSuffix(lowerName, ext) {
			return ext
		}
	}
	return ""
}

func matchesPlatformTokens(stem, goos, goarch string) bool {
	tokens := strings.FieldsFunc(stem, func(r rune) bool {
		return r == '_' || r == '-'
	})
	hasOS := false
	hasArch := false
	for _, tok := range tokens {
		if tok == goos {
			hasOS = true
		}
		if tok == goarch {
			hasArch = true
		}
	}
	return hasOS && hasArch
}

func lookupChecksum(sumsBytes []byte, assetName string) (string, bool) {
	sc := bufio.NewScanner(strings.NewReader(string(sumsBytes)))
	found := ""
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name != assetName {
			continue
		}
		if found != "" {
			return "", false
		}
		h := strings.TrimSpace(fields[0])
		if len(h) != 64 {
			return "", false
		}
		decoded, err := hex.DecodeString(h)
		if err != nil || len(decoded) != 32 {
			return "", false
		}
		found = strings.ToLower(h)
	}
	if sc.Err() != nil || found == "" {
		return "", false
	}
	return found, true
}
