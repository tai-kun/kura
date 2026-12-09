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
	expectedLangs := []string{"ja", "ko", "zh-TW", "zh-CN", "en"}
	if got := tr.AvailableLanguages(); !slices.Equal(got, expectedLangs) {
		t.Fatalf("AvailableLanguages() = %v, want %v", got, expectedLangs)
	}

	enDict := tr.catalogs["en"]
	if len(enDict) == 0 {
		t.Fatalf("expected non-empty en catalog")
	}

	// Act & Assert
	for _, lang := range expectedLangs {
		dict := tr.catalogs[lang]
		if len(dict) == 0 {
			t.Fatalf("expected non-empty %s catalog", lang)
		}
		if lang == "en" {
			continue
		}
		for key, enVal := range enDict {
			val, ok := dict[key]
			if !ok {
				t.Errorf("key %q exists in en.json but missing in %s.json", key, lang)
				continue
			}
			enPH := extractPlaceholders(enVal)
			langPH := extractPlaceholders(val)
			if !slices.Equal(enPH, langPH) {
				t.Errorf("placeholder mismatch for key %q: en=%v %s=%v", key, enPH, lang, langPH)
			}
		}
		for key := range dict {
			if _, ok := enDict[key]; !ok {
				t.Errorf("key %q exists in %s.json but missing in en.json", key, lang)
			}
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

func TestNormalizeLangVariants(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"", "en"},
		{"ja", "ja"},
		{"ja_JP.UTF-8", "ja"},
		{"ko", "ko"},
		{"ko_KR.UTF-8", "ko"},
		{"zh-TW", "zh-TW"},
		{"zh_TW.UTF-8", "zh-TW"},
		{"zh-Hant", "zh-TW"},
		{"zh-Hant-TW", "zh-TW"},
		{"zh-HK", "zh-TW"},
		{"zh_MO", "zh-TW"},
		{"zh-CN", "zh-CN"},
		{"zh_CN.UTF-8", "zh-CN"},
		{"zh-Hans", "zh-CN"},
		{"zh-Hans-CN", "zh-CN"},
		{"zh-SG", "zh-CN"},
		{"zh", "zh-CN"},
		{"en_US.UTF-8", "en"},
		{"fr_FR.UTF-8", "fr"},
	}

	for _, tc := range cases {
		if got := normalizeLang(tc.input); got != tc.want {
			t.Errorf("normalizeLang(%q) = %q, want %q", tc.input, got, tc.want)
		}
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
		for _, lang := range []string{"ja", "ko", "zh-TW", "zh-CN", "en"} {
			if _, ok := tr.catalogs[lang][code]; !ok {
				t.Errorf("error code %q missing from %s.json", code, lang)
			}
		}
	}
}
