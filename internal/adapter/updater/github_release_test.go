package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestGitHubReleaseSource_DualVerificationSuccessAndTamperRejection(t *testing.T) {
	// Arrange
	pubKey, privSeed, err := GenerateReleaseKeyPair()
	if err != nil {
		t.Fatalf("GenerateReleaseKeyPair failed: %v", err)
	}

	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	assetName := fmt.Sprintf("kura_%s_%s%s", runtime.GOOS, runtime.GOARCH, ext)
	payload := []byte("verified-kura-binary-payload")
	sum := sha256.Sum256(payload)
	sumsContent := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), assetName))
	ctxStr, err := FormatReleaseContext("v1.0.0", "tai-kun/kura")
	if err != nil {
		t.Fatalf("FormatReleaseContext failed: %v", err)
	}
	validSig, err := SignReleaseChecksums(privSeed, sumsContent, ctxStr)
	if err != nil {
		t.Fatalf("SignReleaseChecksums failed: %v", err)
	}
	tamperedSig, err := SignReleaseChecksums(privSeed, []byte("tampered"), ctxStr)
	if err != nil {
		t.Fatalf("SignReleaseChecksums (tampered) failed: %v", err)
	}

	serveValidSig := true
	serveTamperedPayload := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write(sumsContent)
		case "/" + ReleaseSignatureFileName:
			if serveValidSig {
				_, _ = w.Write(validSig)
			} else {
				_, _ = w.Write(tamperedSig)
			}
		case "/" + assetName:
			if serveTamperedPayload {
				_, _ = w.Write([]byte("corrupted-payload"))
			} else {
				_, _ = w.Write(payload)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	src := NewGitHubReleaseSource("tai-kun", "kura", pubKey)
	src.allowInsecureTestURLs = true
	src.httpClient = srv.Client()

	rel := domain.ReleaseInfo{
		Version: "v1.0.0",
		Assets: []domain.ReleaseAsset{
			{Name: "SHA256SUMS", DownloadURL: srv.URL + "/SHA256SUMS"},
			{Name: ReleaseSignatureFileName, DownloadURL: srv.URL + "/" + ReleaseSignatureFileName},
			{Name: assetName, DownloadURL: srv.URL + "/" + assetName, Size: int64(len(payload))},
		},
	}

	// Act & Assert: valid ML-DSA-87 signature + valid checksum
	dst := filepath.Join(t.TempDir(), "kura"+ext)
	if err := src.DownloadVerified(context.Background(), rel, dst, nil); err != nil {
		t.Fatalf("expected verified download to succeed, got %v", err)
	}

	// Act & Assert: invalid signature rejected
	serveValidSig = false
	err = src.DownloadVerified(context.Background(), rel, filepath.Join(t.TempDir(), "bad_sig"+ext), nil)
	if domain.ErrorCode(err) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected %s, got %v", domain.ErrCodeSignatureInvalid, err)
	}

	// Act & Assert: checksum mismatch rejected
	serveValidSig = true
	serveTamperedPayload = true
	err = src.DownloadVerified(context.Background(), rel, filepath.Join(t.TempDir(), "bad_hash"+ext), nil)
	if domain.ErrorCode(err) != domain.ErrCodeChecksumMismatch {
		t.Fatalf("expected %s, got %v", domain.ErrCodeChecksumMismatch, err)
	}
}

func TestGitHubReleaseSource_FailClosedOnEmptyOrMalformedPublicKey(t *testing.T) {
	// Arrange
	rel := domain.ReleaseInfo{Version: "v1.0.0"}
	emptySrc := NewGitHubReleaseSource("tai-kun", "kura", "")
	badSrc := NewGitHubReleaseSource("tai-kun", "kura", "not-a-valid-key")

	// Act
	errEmpty := emptySrc.DownloadVerified(context.Background(), rel, filepath.Join(t.TempDir(), "a"), nil)
	errBad := badSrc.DownloadVerified(context.Background(), rel, filepath.Join(t.TempDir(), "b"), nil)

	// Assert
	if domain.ErrorCode(errEmpty) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected %s for empty key, got %v", domain.ErrCodeSignatureInvalid, errEmpty)
	}
	if domain.ErrorCode(errBad) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected %s for malformed key, got %v", domain.ErrCodeSignatureInvalid, errBad)
	}
}

func TestGitHubReleaseSource_ValidateURLAndPlatformSelection(t *testing.T) {
	// Arrange
	src := NewGitHubReleaseSource("tai-kun", "kura", "")
	assets := []domain.ReleaseAsset{
		{Name: "kura_v1.0.0_linux_arm64.tar.gz"},
		{Name: "kura_v1.0.0_linux_amd64.tar.gz"},
	}

	// Act
	errHTTP := src.validateURL("http://github.com/tai-kun/kura")
	errEvil := src.validateURL("https://evil.example.com/payload.tar.gz")
	errOK := src.validateURL("https://objects.githubusercontent.com/release/kura.tar.gz")
	_, okArm := selectPlatformAsset(assets, "linux", "arm")
	matchedArm64, okArm64 := selectPlatformAsset(assets, "linux", "arm64")

	// Assert
	if errHTTP == nil || errEvil == nil {
		t.Fatalf("expected HTTP and untrusted host to be rejected")
	}
	if errOK != nil {
		t.Fatalf("expected trusted GitHub host to pass, got %v", errOK)
	}
	if okArm {
		t.Fatalf("expected arm not to match arm64 asset")
	}
	if !okArm64 || matchedArm64.Name != "kura_v1.0.0_linux_arm64.tar.gz" {
		t.Fatalf("expected arm64 asset match, got %+v ok=%v", matchedArm64, okArm64)
	}
}

func TestLookupChecksum_RejectsDuplicatesAndAcceptsDotSlash(t *testing.T) {
	// Arrange
	validHash := strings.Repeat("a", 64)
	otherHash := strings.Repeat("b", 64)
	dotSlash := []byte(validHash + "  ./kura_linux_amd64.tar.gz\n")
	duplicate := []byte(validHash + "  kura_linux_amd64.tar.gz\n" + otherHash + "  kura_linux_amd64.tar.gz\n")

	// Act
	got, okDot := lookupChecksum(dotSlash, "kura_linux_amd64.tar.gz")
	_, okDup := lookupChecksum(duplicate, "kura_linux_amd64.tar.gz")

	// Assert
	if !okDot || got != validHash {
		t.Fatalf("expected ./ prefix checksum to match, got ok=%v hash=%q", okDot, got)
	}
	if okDup {
		t.Fatalf("expected duplicate SHA256SUMS entries for same asset to be rejected")
	}
}
