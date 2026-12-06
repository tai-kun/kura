package updater

import (
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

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
