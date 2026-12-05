package i18n

import (
	"maps"
	"regexp"
	"slices"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

var placeholderRe = regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)

func extractPlaceholders(s string) []string {
	matches := placeholderRe.FindAllStringSubmatch(s, -1)
	seen := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		seen[m[1]] = struct{}{}
	}
	return slices.Sorted(maps.Keys(seen))
}

func TestLocaleCatalogParity(t *testing.T) {
	// Arrange
	tr, err := NewEmbeddedTranslator()
	if err != nil {
		t.Fatalf("NewEmbeddedTranslator failed: %v", err)
	}
	enDict := tr.catalogs["en"]
	jaDict := tr.catalogs["ja"]

	// Act & Assert
	if len(enDict) == 0 || len(jaDict) == 0 {
		t.Fatalf("expected non-empty catalogs: en=%d ja=%d", len(enDict), len(jaDict))
	}

	for key, enVal := range enDict {
		jaVal, ok := jaDict[key]
		if !ok {
			t.Errorf("key %q exists in en.json but missing in ja.json", key)
			continue
		}
		enPH := extractPlaceholders(enVal)
		jaPH := extractPlaceholders(jaVal)
		if !slices.Equal(enPH, jaPH) {
			t.Errorf("placeholder mismatch for key %q: en=%v ja=%v", key, enPH, jaPH)
		}
	}

	for key := range jaDict {
		if _, ok := enDict[key]; !ok {
			t.Errorf("key %q exists in ja.json but missing in en.json", key)
		}
	}
}

func TestTranslatorFallbackAndInterpolation(t *testing.T) {
	// Arrange
	tr, err := NewEmbeddedTranslator()
	if err != nil {
		t.Fatalf("NewEmbeddedTranslator failed: %v", err)
	}

	// Act
	jaMsg := tr.T("ja_JP.UTF-8", "error.target.unmounted", map[string]any{"mount_point": "/mnt/backup"})
	fallbackMsg := tr.T("fr", "update.badge", map[string]any{"version": "v1.2.3"})
	missingMsg := tr.T("en", "nonexistent.key", nil)

	// Assert
	if jaMsg != "外付けドライブ（/mnt/backup）が接続されていないため、バックアップをスキップしました。" {
		t.Fatalf("unexpected ja translation: %q", jaMsg)
	}
	if fallbackMsg != "Update v1.2.3" {
		t.Fatalf("unexpected fallback translation: %q", fallbackMsg)
	}
	if missingMsg != "nonexistent.key" {
		t.Fatalf("expected raw key on missing translation, got %q", missingMsg)
	}
}

func TestAllDomainErrorCodesExistInCatalogs(t *testing.T) {
	// Arrange
	tr, err := NewEmbeddedTranslator()
	if err != nil {
		t.Fatalf("NewEmbeddedTranslator failed: %v", err)
	}
	codes := []string{
		domain.ErrCodeInvalidConfig,
		domain.ErrCodeProfileNotFound,
		domain.ErrCodeTargetNotFound,
		domain.ErrCodeProviderNotFound,
		domain.ErrCodeTargetUnmounted,
		domain.ErrCodeTargetRestoreOnly,
		domain.ErrCodeTargetDisabled,
		domain.ErrCodeMinKeepGuard,
		domain.ErrCodeProcessLocked,
		domain.ErrCodeLockActiveOtherHost,
		domain.ErrCodeLockActiveSameHost,
		domain.ErrCodeLockTooFresh,
		domain.ErrCodeSecretNotFound,
		domain.ErrCodeEngineFailed,
		domain.ErrCodeEngineTransient,
		domain.ErrCodeEngineRepoLocked,
		domain.ErrCodeMountNotSupported,
		domain.ErrCodeUpgradeBlockedJob,
		domain.ErrCodeUpgradeBlockedMount,
		domain.ErrCodeChecksumMismatch,
		domain.ErrCodeSignatureInvalid,
		domain.ErrCodeNoUpdateAvailable,
		domain.ErrCodeCanceled,
		domain.ErrCodeIO,
	}

	// Act & Assert
	for _, code := range codes {
		for _, lang := range []string{"en", "ja"} {
			if _, ok := tr.catalogs[lang][code]; !ok {
				t.Errorf("error code %q missing from %s.json", code, lang)
			}
		}
	}
}
