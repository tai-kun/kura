package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"aead.dev/minisign"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/resilience"
)

// GitHubReleaseSource fetches releases from GitHub and enforces SHA256SUMS + minisig dual verification.
type GitHubReleaseSource struct {
	owner      string
	repo       string
	publicKey  string
	apiBaseURL string
	httpClient *http.Client
	breaker    *resilience.CircuitBreaker
}

// NewGitHubReleaseSource creates a GitHubReleaseSource for owner/repo verified against publicKey.
func NewGitHubReleaseSource(owner, repo, publicKey string) *GitHubReleaseSource {
	return &GitHubReleaseSource{
		owner:      owner,
		repo:       repo,
		publicKey:  publicKey,
		apiBaseURL: "https://api.github.com",
		httpClient: &http.Client{Timeout: 2 * time.Minute},
		breaker:    resilience.NewCircuitBreaker(3, time.Minute),
	}
}

type ghReleaseResponse struct {
	TagName     string    `json:"tag_name"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

// Latest fetches the latest GitHub release metadata.
func (s *GitHubReleaseSource) Latest(ctx context.Context) (domain.ReleaseInfo, error) {
	var out domain.ReleaseInfo
	err := s.breaker.Execute(func() error {
		var callErr error
		out, callErr = s.fetchLatest(ctx)
		return callErr
	})
	return out, err
}

func (s *GitHubReleaseSource) fetchLatest(ctx context.Context) (domain.ReleaseInfo, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/releases/latest", strings.TrimRight(s.apiBaseURL, "/"), s.owner, s.repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return domain.ReleaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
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

	var payload ghReleaseResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return domain.ReleaseInfo{}, err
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

// DownloadVerified downloads the platform asset and verifies both SHA256SUMS.minisig and SHA256SUMS.
func (s *GitHubReleaseSource) DownloadVerified(
	ctx context.Context,
	release domain.ReleaseInfo,
	dstPath string,
	onProgress func(downloaded, total int64),
) error {
	if strings.TrimSpace(s.publicKey) == "" {
		return domain.NewCodedError(domain.ErrCodeSignatureInvalid, nil)
	}
	var parsedPub minisign.PublicKey
	if err := parsedPub.UnmarshalText([]byte(strings.TrimSpace(s.publicKey))); err != nil {
		return domain.WrapCodedError(domain.ErrCodeSignatureInvalid, err, nil)
	}
	sumsAsset, ok := findAssetByName(release.Assets, "SHA256SUMS")
	if !ok {
		return domain.NewCodedError(domain.ErrCodeChecksumMismatch, nil)
	}
	sigAsset, ok := findAssetByName(release.Assets, "SHA256SUMS.minisig")
	if !ok {
		return domain.NewCodedError(domain.ErrCodeSignatureInvalid, nil)
	}
	pkgAsset, ok := selectPlatformAsset(release.Assets, runtime.GOOS, runtime.GOARCH)
	if !ok {
		return domain.NewCodedError(domain.ErrCodeNoUpdateAvailable, nil)
	}

	sumsBytes, err := s.downloadBytes(ctx, sumsAsset.DownloadURL)
	if err != nil {
		return err
	}
	sigBytes, err := s.downloadBytes(ctx, sigAsset.DownloadURL)
	if err != nil {
		return err
	}

	if err := VerifyMinisig(s.publicKey, sumsBytes, sigBytes); err != nil {
		return err
	}

	expectedHash, ok := lookupChecksum(sumsBytes, pkgAsset.Name)
	if !ok {
		return domain.NewCodedError(domain.ErrCodeChecksumMismatch, nil)
	}

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}

	tmpPath := dstPath + ".download"
	actualHash, err := s.downloadFileWithHash(ctx, pkgAsset.DownloadURL, tmpPath, pkgAsset.Size, onProgress)
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	if !strings.EqualFold(actualHash, expectedHash) {
		_ = os.Remove(tmpPath)
		return domain.NewCodedError(domain.ErrCodeChecksumMismatch, nil)
	}

	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{"detail": err.Error()})
	}
	return nil
}

// VerifyMinisig verifies a minisign signature over data against the encoded public key.
func VerifyMinisig(publicKeyStr string, data, sigBytes []byte) error {
	var pub minisign.PublicKey
	if err := pub.UnmarshalText([]byte(strings.TrimSpace(publicKeyStr))); err != nil {
		return domain.WrapCodedError(domain.ErrCodeSignatureInvalid, err, nil)
	}
	if !minisign.Verify(pub, data, sigBytes) {
		return domain.NewCodedError(domain.ErrCodeSignatureInvalid, nil)
	}
	return nil
}

func (s *GitHubReleaseSource) downloadBytes(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
		return nil, fmt.Errorf("download %s returned status %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
}

func (s *GitHubReleaseSource) downloadFileWithHash(
	ctx context.Context,
	url, dstPath string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Kura-Updater")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", fmt.Errorf("empty HTTP response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s returned status %d", url, resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var downloaded int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return "", err
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			if onProgress != nil {
				onProgress(downloaded, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}

	if err := f.Sync(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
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
	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		if lower == "sha256sums" || strings.HasSuffix(lower, ".minisig") {
			continue
		}
		if strings.Contains(lower, goos) && strings.Contains(lower, goarch) {
			return a, true
		}
	}
	return domain.ReleaseAsset{}, false
}

func lookupChecksum(sumsBytes []byte, assetName string) (string, bool) {
	sc := bufio.NewScanner(strings.NewReader(string(sumsBytes)))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == assetName {
			return fields[0], true
		}
	}
	return "", false
}
