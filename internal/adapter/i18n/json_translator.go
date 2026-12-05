package i18n

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/tai-kun/kura/locales"
)

const FallbackLang = "en"

// JSONTranslator resolves localized messages from embedded JSON catalogs.
type JSONTranslator struct {
	catalogs map[string]map[string]string
	langs    []string
}

// NewEmbeddedTranslator loads ja/en catalogs embedded at compile time.
func NewEmbeddedTranslator() (*JSONTranslator, error) {
	return NewTranslatorFromFS(locales.FS)
}

// NewTranslatorFromFS loads *.json translation catalogs from the given filesystem.
func NewTranslatorFromFS(fsys fs.FS) (*JSONTranslator, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read locale directory: %w", err)
	}

	catalogs := make(map[string]map[string]string)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		lang := strings.TrimSuffix(entry.Name(), ".json")
		raw, err := fs.ReadFile(fsys, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read locale %s: %w", entry.Name(), err)
		}
		var dict map[string]string
		if err := json.Unmarshal(raw, &dict); err != nil {
			return nil, fmt.Errorf("parse locale %s: %w", entry.Name(), err)
		}
		catalogs[lang] = dict
	}

	langs := slices.Sorted(maps.Keys(catalogs))
	return &JSONTranslator{
		catalogs: catalogs,
		langs:    langs,
	}, nil
}

// T translates key into lang (falling back to English) and interpolates named {param} placeholders.
func (t *JSONTranslator) T(lang, key string, params map[string]any) string {
	normLang := normalizeLang(lang)
	msg, ok := t.lookup(normLang, key)
	if !ok && normLang != FallbackLang {
		msg, ok = t.lookup(FallbackLang, key)
	}
	if !ok {
		return key
	}

	if len(params) == 0 {
		return msg
	}

	args := make([]string, 0, len(params)*2)
	for k, v := range params {
		args = append(args, "{"+k+"}", fmt.Sprint(v))
	}
	return strings.NewReplacer(args...).Replace(msg)
}

// AvailableLanguages returns all loaded language codes in sorted order.
func (t *JSONTranslator) AvailableLanguages() []string {
	return slices.Clone(t.langs)
}

// Catalog returns a copy of the resolved catalog for lang merged over the English fallback.
func (t *JSONTranslator) Catalog(lang string) map[string]string {
	out := make(map[string]string)
	if base, ok := t.catalogs[FallbackLang]; ok {
		maps.Copy(out, base)
	}
	normLang := normalizeLang(lang)
	if dict, ok := t.catalogs[normLang]; ok {
		maps.Copy(out, dict)
	}
	return out
}

func (t *JSONTranslator) lookup(lang, key string) (string, bool) {
	dict, ok := t.catalogs[lang]
	if !ok {
		return "", false
	}
	val, exists := dict[key]
	return val, exists
}

func normalizeLang(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		return FallbackLang
	}
	if idx := strings.IndexAny(lang, "-_."); idx > 0 {
		lang = lang[:idx]
	}
	return lang
}
