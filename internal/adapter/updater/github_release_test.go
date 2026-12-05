package updater

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"

	"aead.dev/minisign"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestGitHubReleaseSource_DualVerificationSuccessAndTamperRejection(t *testing.T) {
	// Arrange
	pub, priv, err := minisign.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey failed: %v", err)
	}
	pubText, err := pub.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText failed: %v", err)
	}

	assetName := fmt.Sprintf("kura_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	payload := []byte("verified-kura-binary-payload")
	sum := sha256.Sum256(payload)
	sumsContent := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), assetName))
	validSig := minisign.Sign(priv, sumsContent)
	tamperedSig := minisign.Sign(priv, []byte("tampered"))

	serveValidSig := true
	serveTamperedPayload := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write(sumsContent)
		case "/SHA256SUMS.minisig":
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

	src := NewGitHubReleaseSource("tai-kun", "kura", string(pubText))
	src.httpClient = srv.Client()

	rel := domain.ReleaseInfo{
		Version: "v1.0.0",
		Assets: []domain.ReleaseAsset{
			{Name: "SHA256SUMS", DownloadURL: srv.URL + "/SHA256SUMS"},
			{Name: "SHA256SUMS.minisig", DownloadURL: srv.URL + "/SHA256SUMS.minisig"},
			{Name: assetName, DownloadURL: srv.URL + "/" + assetName, Size: int64(len(payload))},
		},
	}

	// Act & Assert: valid signature + valid checksum
	dst := filepath.Join(t.TempDir(), "kura.tar.gz")
	if err := src.DownloadVerified(context.Background(), rel, dst, nil); err != nil {
		t.Fatalf("expected verified download to succeed, got %v", err)
	}

	// Act & Assert: invalid signature rejected
	serveValidSig = false
	err = src.DownloadVerified(context.Background(), rel, filepath.Join(t.TempDir(), "bad_sig.tar.gz"), nil)
	if domain.ErrorCode(err) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected %s, got %v", domain.ErrCodeSignatureInvalid, err)
	}

	// Act & Assert: checksum mismatch rejected
	serveValidSig = true
	serveTamperedPayload = true
	err = src.DownloadVerified(context.Background(), rel, filepath.Join(t.TempDir(), "bad_hash.tar.gz"), nil)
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
