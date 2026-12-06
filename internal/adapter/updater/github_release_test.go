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

	assetName := fmt.Sprintf("kura_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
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

func TestVerifyReleaseSignature_RejectsContextTamperingAndWrongKey(t *testing.T) {
	// Arrange
	pubKey, privSeed, err := GenerateReleaseKeyPair()
	if err != nil {
		t.Fatalf("GenerateReleaseKeyPair failed: %v", err)
	}
	otherPubKey, _, err := GenerateReleaseKeyPair()
	if err != nil {
		t.Fatalf("GenerateReleaseKeyPair (other) failed: %v", err)
	}
	data := []byte("0123456789abcdef  kura_linux_amd64.tar.gz\n")
	sig, err := SignReleaseChecksums(privSeed, data, "kura-release:v1.2.3:tai-kun/kura")
	if err != nil {
		t.Fatalf("SignReleaseChecksums failed: %v", err)
	}
	tamperedContextSig := []byte(strings.Replace(string(sig), "v1.2.3", "v9.9.9", 1))

	// Act
	errValid := VerifyReleaseSignature(pubKey, data, sig, "v1.2.3", "tai-kun/kura")
	errWrongKey := VerifyReleaseSignature(otherPubKey, data, sig, "v1.2.3", "tai-kun/kura")
	errTamperedCtx := VerifyReleaseSignature(pubKey, data, tamperedContextSig, "v9.9.9", "tai-kun/kura")
	errWrongVersion := VerifyReleaseSignature(pubKey, data, sig, "v1.2.4", "tai-kun/kura")

	// Assert
	if errValid != nil {
		t.Fatalf("expected valid signature to pass, got %v", errValid)
	}
	if domain.ErrorCode(errWrongKey) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected signature invalid for wrong key, got %v", errWrongKey)
	}
	if domain.ErrorCode(errTamperedCtx) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected signature invalid when context is tampered, got %v", errTamperedCtx)
	}
	if domain.ErrorCode(errWrongVersion) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected signature invalid on version mismatch, got %v", errWrongVersion)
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

func TestValidateReleaseContextBinding(t *testing.T) {
	// Act
	errMatch := validateReleaseContextBinding("kura-release:v1.2.3:tai-kun/kura", "v1.2.3", "tai-kun/kura")
	errVerMismatch := validateReleaseContextBinding("kura-release:v1.0.0:tai-kun/kura", "v1.2.3", "tai-kun/kura")
	errRepoMismatch := validateReleaseContextBinding("kura-release:v1.2.3:evil/kura", "v1.2.3", "tai-kun/kura")
	errMissing := validateReleaseContextBinding("timestamp:123 file:SHA256SUMS", "v1.2.3", "tai-kun/kura")
	errExtraSeg := validateReleaseContextBinding("kura-release:v1.2.3:tai-kun/kura:extra", "v1.2.3", "tai-kun/kura")
	errDuplicate := validateReleaseContextBinding("kura-release:v1.2.3:tai-kun/kura kura-release:v1.2.3:tai-kun/kura", "v1.2.3", "tai-kun/kura")

	// Assert
	if errMatch != nil {
		t.Fatalf("expected matching binding to pass, got %v", errMatch)
	}
	if domain.ErrorCode(errVerMismatch) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected signature invalid on version mismatch, got %v", errVerMismatch)
	}
	if domain.ErrorCode(errRepoMismatch) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected signature invalid on repo mismatch, got %v", errRepoMismatch)
	}
	if domain.ErrorCode(errMissing) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected signature invalid when release binding is missing, got %v", errMissing)
	}
	if domain.ErrorCode(errExtraSeg) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected signature invalid for extra segment, got %v", errExtraSeg)
	}
	if domain.ErrorCode(errDuplicate) != domain.ErrCodeSignatureInvalid {
		t.Fatalf("expected signature invalid for duplicate binding, got %v", errDuplicate)
	}
}
