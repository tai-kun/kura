package updater

import (
	"crypto/mldsa"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
)

const (
	// ReleaseSignatureFileName is the release asset filename carrying the ML-DSA-87 signature over SHA256SUMS.
	ReleaseSignatureFileName = "SHA256SUMS.mldsa87.sig"
	// SignatureFormatVersion identifies the Kura release signature envelope format.
	SignatureFormatVersion = "kura-sig-v1"
	// SignatureAlgorithm identifies the FIPS 204 parameter set used for release signatures.
	SignatureAlgorithm = "ML-DSA-87"
	// PublicKeyPrefix prefixes base64-encoded ML-DSA-87 public keys.
	PublicKeyPrefix = "mldsa87:"
	// PrivateKeySeedPrefix prefixes base64-encoded 32-byte ML-DSA-87 private key seeds.
	PrivateKeySeedPrefix = "mldsa87-seed:"
	trustedBindPrefix    = "kura-release:"
	maxMLDSAContextBytes = 255
)

type parsedReleaseSignature struct {
	Context   string
	Signature []byte
}

// GenerateReleaseKeyPair generates a new FIPS 204 ML-DSA-87 key pair encoded for Kura release signing.
func GenerateReleaseKeyPair() (publicKey, privateKeySeed string, err error) {
	priv, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		return "", "", fmt.Errorf("generate ML-DSA-87 key: %w", err)
	}
	pubBytes := priv.PublicKey().Bytes()
	seedBytes := priv.Bytes()
	defer clear(seedBytes)

	publicKey = PublicKeyPrefix + base64.StdEncoding.EncodeToString(pubBytes)
	privateKeySeed = PrivateKeySeedPrefix + base64.StdEncoding.EncodeToString(seedBytes)
	return publicKey, privateKeySeed, nil
}

// ParseReleasePublicKey decodes a prefixed base64 ML-DSA-87 public key string.
func ParseReleasePublicKey(encoded string) (*mldsa.PublicKey, error) {
	trimmed := strings.TrimSpace(encoded)
	if !strings.HasPrefix(trimmed, PublicKeyPrefix) {
		return nil, fmt.Errorf("public key must start with %q", PublicKeyPrefix)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(trimmed, PublicKeyPrefix))
	if err != nil {
		return nil, fmt.Errorf("decode public key base64: %w", err)
	}
	pub, err := mldsa.NewPublicKey(mldsa.MLDSA87(), raw)
	if err != nil {
		return nil, fmt.Errorf("parse ML-DSA-87 public key: %w", err)
	}
	return pub, nil
}

// ParseReleasePrivateKey decodes a prefixed base64 ML-DSA-87 private key seed.
func ParseReleasePrivateKey(encoded string) (*mldsa.PrivateKey, error) {
	trimmed := strings.TrimSpace(encoded)
	if !strings.HasPrefix(trimmed, PrivateKeySeedPrefix) {
		return nil, fmt.Errorf("private key seed must start with %q", PrivateKeySeedPrefix)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(trimmed, PrivateKeySeedPrefix))
	if err != nil {
		return nil, fmt.Errorf("decode private key seed base64: %w", err)
	}
	defer clear(seed)

	priv, err := mldsa.NewPrivateKey(mldsa.MLDSA87(), seed)
	if err != nil {
		return nil, fmt.Errorf("parse ML-DSA-87 private key: %w", err)
	}
	return priv, nil
}

// FormatReleaseContext constructs the FIPS 204 context string binding a signature to a release version and repository.
func FormatReleaseContext(version, repo string) (string, error) {
	ver := strings.TrimSpace(version)
	r := strings.TrimSpace(repo)
	if ver == "" || r == "" {
		return "", fmt.Errorf("version and repo must be non-empty")
	}
	ctx := trustedBindPrefix + ver + ":" + r
	if hasControlChar(ctx) || strings.ContainsAny(ctx, " \t") {
		return "", fmt.Errorf("release context contains invalid characters")
	}
	if len(ctx) > maxMLDSAContextBytes {
		return "", fmt.Errorf("release context exceeds %d bytes", maxMLDSAContextBytes)
	}
	return ctx, nil
}

// SignReleaseChecksums signs data using an ML-DSA-87 private key seed and FIPS 204 context binding.
func SignReleaseChecksums(privateKeySeed string, data []byte, contextStr string) ([]byte, error) {
	ctx := strings.TrimSpace(contextStr)
	if ctx == "" {
		return nil, fmt.Errorf("signing context must be non-empty")
	}
	if hasControlChar(ctx) {
		return nil, fmt.Errorf("signing context contains control characters")
	}
	if len(ctx) > maxMLDSAContextBytes {
		return nil, fmt.Errorf("signing context exceeds %d bytes", maxMLDSAContextBytes)
	}
	if err := validateReleaseContextBinding(ctx, "", ""); err != nil {
		return nil, err
	}

	priv, err := ParseReleasePrivateKey(privateKeySeed)
	if err != nil {
		return nil, err
	}
	sig, err := priv.Sign(nil, data, &mldsa.Options{Context: ctx})
	if err != nil {
		return nil, fmt.Errorf("sign with ML-DSA-87: %w", err)
	}

	var b strings.Builder
	b.WriteString(SignatureFormatVersion)
	b.WriteByte('\n')
	b.WriteString("algorithm: ")
	b.WriteString(SignatureAlgorithm)
	b.WriteByte('\n')
	b.WriteString("context: ")
	b.WriteString(ctx)
	b.WriteByte('\n')
	b.WriteString("signature: ")
	b.WriteString(base64.StdEncoding.EncodeToString(sig))
	b.WriteByte('\n')
	return []byte(b.String()), nil
}

// VerifyReleaseSignature verifies a Kura ML-DSA-87 signature envelope over data and checks release context binding.
func VerifyReleaseSignature(publicKeyStr string, data, sigBytes []byte, expectedVersion, expectedRepo string) error {
	pub, err := ParseReleasePublicKey(publicKeyStr)
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeSignatureInvalid, err, nil)
	}
	parsed, err := parseReleaseSignatureEnvelope(sigBytes)
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeSignatureInvalid, err, nil)
	}
	if hasControlChar(parsed.Context) {
		return domain.NewCodedError(domain.ErrCodeSignatureInvalid, map[string]any{
			"reason": "signature context contains control characters",
		})
	}
	if len(parsed.Context) > maxMLDSAContextBytes {
		return domain.NewCodedError(domain.ErrCodeSignatureInvalid, map[string]any{
			"reason": "signature context exceeds maximum length",
		})
	}
	if err := validateReleaseContextBinding(parsed.Context, expectedVersion, expectedRepo); err != nil {
		return err
	}
	if err := mldsa.Verify(pub, data, parsed.Signature, &mldsa.Options{Context: parsed.Context}); err != nil {
		return domain.WrapCodedError(domain.ErrCodeSignatureInvalid, err, nil)
	}
	return nil
}

func parseReleaseSignatureEnvelope(sigBytes []byte) (parsedReleaseSignature, error) {
	normalized := strings.ReplaceAll(string(sigBytes), "\r\n", "\n")
	lines := strings.Split(strings.TrimSpace(normalized), "\n")
	if len(lines) != 4 {
		return parsedReleaseSignature{}, fmt.Errorf("expected 4 lines in signature envelope, got %d", len(lines))
	}
	if strings.TrimSpace(lines[0]) != SignatureFormatVersion {
		return parsedReleaseSignature{}, fmt.Errorf("unsupported signature format %q", lines[0])
	}
	algo, ok := strings.CutPrefix(lines[1], "algorithm: ")
	if !ok || strings.TrimSpace(algo) != SignatureAlgorithm {
		return parsedReleaseSignature{}, fmt.Errorf("unsupported signature algorithm %q", lines[1])
	}
	ctx, ok := strings.CutPrefix(lines[2], "context: ")
	if !ok || strings.TrimSpace(ctx) == "" {
		return parsedReleaseSignature{}, fmt.Errorf("missing signature context")
	}
	sigB64, ok := strings.CutPrefix(lines[3], "signature: ")
	if !ok || strings.TrimSpace(sigB64) == "" {
		return parsedReleaseSignature{}, fmt.Errorf("missing signature payload")
	}
	rawSig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil {
		return parsedReleaseSignature{}, fmt.Errorf("decode signature base64: %w", err)
	}
	if len(rawSig) != mldsa.MLDSA87SignatureSize {
		return parsedReleaseSignature{}, fmt.Errorf("unexpected ML-DSA-87 signature size %d", len(rawSig))
	}
	return parsedReleaseSignature{
		Context:   strings.TrimSpace(ctx),
		Signature: rawSig,
	}, nil
}

func validateReleaseContextBinding(contextStr, expectedVersion, expectedRepo string) error {
	foundBinding := false
	for _, field := range strings.Fields(contextStr) {
		if !strings.HasPrefix(field, trustedBindPrefix) {
			continue
		}
		if foundBinding {
			return domain.NewCodedError(domain.ErrCodeSignatureInvalid, map[string]any{
				"reason": "duplicate release binding in signature context",
			})
		}
		parts := strings.Split(strings.TrimPrefix(field, trustedBindPrefix), ":")
		if len(parts) != 2 {
			return domain.NewCodedError(domain.ErrCodeSignatureInvalid, map[string]any{
				"reason": "malformed release binding in signature context",
			})
		}
		boundVer := strings.TrimPrefix(strings.TrimSpace(parts[0]), "v")
		boundRepo := strings.TrimSpace(parts[1])
		if boundVer == "" || boundRepo == "" {
			return domain.NewCodedError(domain.ErrCodeSignatureInvalid, map[string]any{
				"reason": "empty release binding field in signature context",
			})
		}
		if expectedVersion != "" {
			expVer := strings.TrimPrefix(strings.TrimSpace(expectedVersion), "v")
			if boundVer != expVer {
				return domain.NewCodedError(domain.ErrCodeSignatureInvalid, map[string]any{
					"reason": "signature context version mismatch",
				})
			}
		}
		if expectedRepo != "" && !strings.EqualFold(boundRepo, expectedRepo) {
			return domain.NewCodedError(domain.ErrCodeSignatureInvalid, map[string]any{
				"reason": "signature context repository mismatch",
			})
		}
		foundBinding = true
	}
	if (expectedVersion != "" || expectedRepo != "") && !foundBinding {
		return domain.NewCodedError(domain.ErrCodeSignatureInvalid, map[string]any{
			"reason": "missing release binding in signature context",
		})
	}
	return nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
