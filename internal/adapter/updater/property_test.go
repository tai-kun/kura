//declscope:namespace githubRelease

package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/resilience"
)

func TestProperty_LookupChecksum_RejectsDuplicatesAndMalformedHashes(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(28, 777))
	validCount, rejectedCount := 0, 0

	// Act
	for i := range 500 {
		asset := fmt.Sprintf("kura_%d_linux_amd64.tar.gz", i)
		sum := sha256.Sum256([]byte(asset))
		validHash := hex.EncodeToString(sum[:])

		var content string
		var shouldAccept bool
		switch rng.IntN(6) {
		case 0:
			content = fmt.Sprintf("%s  %s\n", validHash, asset)
			shouldAccept = true
		case 1:
			content = fmt.Sprintf("%s *./%s\n", strings.ToUpper(validHash), asset)
			shouldAccept = true
		case 2:
			content = fmt.Sprintf("%s  %s\n%s  %s\n", validHash, asset, validHash, asset)
			shouldAccept = false
		case 3:
			content = fmt.Sprintf("%s  %s\n", validHash[:60], asset)
			shouldAccept = false
		case 4:
			content = fmt.Sprintf("%s  %s\n", strings.Repeat("z", 64), asset)
			shouldAccept = false
		default:
			content = fmt.Sprintf("%s  other-asset.tar.gz\n", validHash)
			shouldAccept = false
		}

		got, ok := lookupChecksum([]byte(content), asset)
		if shouldAccept {
			if !ok || got != validHash {
				t.Fatalf("expected lookupChecksum to accept %q, got ok=%v hash=%q", content, ok, got)
			}
			validCount++
		} else {
			if ok {
				t.Fatalf("expected lookupChecksum to reject %q, got hash=%q", content, got)
			}
			rejectedCount++
		}
	}

	// Assert
	if validCount == 0 || rejectedCount == 0 {
		t.Fatalf("vacuous lookupChecksum PBT: valid=%d rejected=%d", validCount, rejectedCount)
	}
}

func TestGitHubReleaseSource_BreakerIgnoresCancelAndNoUpdateAndProtectsDownload(t *testing.T) {
	// Arrange
	var hits atomic.Int32
	var mode atomic.Int32 // 0=prerelease (NoUpdateAvailable), 1=500 error
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if mode.Load() == 0 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v1.0.0-rc.1","prerelease":true}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	pub, _, err := GenerateReleaseKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	src := NewGitHubReleaseSource("tai-kun", "kura", pub)
	src.ConfigureTestEndpoint(srv.URL, srv.Client())

	// Act: Prerelease (ErrCodeNoUpdateAvailable) repeated 5 times must NOT open breaker
	for range 5 {
		_, lerr := src.Latest(context.Background())
		if domain.ErrorCode(lerr) != domain.ErrCodeNoUpdateAvailable {
			t.Fatalf("expected ErrCodeNoUpdateAvailable, got %v", lerr)
		}
	}
	if src.breaker.State() != resilience.StateClosed {
		t.Fatalf("expected breaker to remain closed on ErrCodeNoUpdateAvailable, got %s", src.breaker.State())
	}

	// Act: Canceled context must NOT open breaker
	for range 5 {
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _ = src.Latest(cctx)
	}
	if src.breaker.State() != resilience.StateClosed {
		t.Fatalf("expected breaker to remain closed on context.Canceled, got %s", src.breaker.State())
	}

	// Act: 3 HTTP 500s open breaker, and DownloadVerified fails fast with ErrCircuitOpen
	mode.Store(1)
	for range 3 {
		_, _ = src.Latest(context.Background())
	}
	if src.breaker.State() != resilience.StateOpen {
		t.Fatalf("expected breaker to open after 3 server errors, got %s", src.breaker.State())
	}
	hitsBefore := hits.Load()
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	dlErr := src.DownloadVerified(context.Background(), domain.ReleaseInfo{
		Version: "v2.0.0",
		Assets: []domain.ReleaseAsset{
			{Name: "SHA256SUMS", DownloadURL: srv.URL + "/SHA256SUMS"},
			{Name: ReleaseSignatureFileName, DownloadURL: srv.URL + "/" + ReleaseSignatureFileName},
			{Name: fmt.Sprintf("kura_%s_%s%s", runtime.GOOS, runtime.GOARCH, ext), DownloadURL: srv.URL + "/pkg"},
		},
	}, filepath.Join(t.TempDir(), "out"+ext), nil)

	// Assert
	if !errors.Is(dlErr, resilience.ErrCircuitOpen) {
		t.Fatalf("expected DownloadVerified to fail fast with ErrCircuitOpen, got %v", dlErr)
	}
	if hits.Load() != hitsBefore {
		t.Fatalf("expected zero HTTP calls when circuit breaker is open")
	}
}
