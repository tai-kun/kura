package i18n

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/tai-kun/kura/locales"
)

const FallbackLang = "en"

var canonicalLangOrder = []string{"ja", "ko", "zh-TW", "zh-CN", "en"}

// JSONTranslator resolves localized messages from embedded JSON catalogs.
type JSONTranslator struct {
	catalogs map[string]map[string]string
	merged   map[string]map[string]string
	langs    []string
}

// NewEmbeddedTranslator loads embedded locale catalogs compiled into the binary.
func NewEmbeddedTranslator() (*JSONTranslator, error) {
	return NewTranslatorFromFS(locales.FS)
}

// NewTranslatorFromFS loads *.json translation catalogs from the given filesystem.
func NewTranslatorFromFS(fsys fs.FS) (*JSONTranslator, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read locale directory: %w", err)
	}

	catalogs := make(map[string]map[string]string, len(entries))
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

	base := catalogs[FallbackLang]
	merged := make(map[string]map[string]string, len(catalogs))
	for lang, dict := range catalogs {
		m := make(map[string]string, len(base)+len(dict))
		maps.Copy(m, base)
		maps.Copy(m, dict)
		merged[lang] = m
	}

	langs := make([]string, 0, len(catalogs))
	seen := make(map[string]struct{}, len(catalogs))
	for _, code := range canonicalLangOrder {
		if _, ok := catalogs[code]; ok {
			langs = append(langs, code)
			seen[code] = struct{}{}
		}
	}
	var extras []string
	for code := range catalogs {
		if _, ok := seen[code]; !ok {
			extras = append(extras, code)
		}
	}
	slices.Sort(extras)
	langs = append(langs, extras...)

	return &JSONTranslator{
		catalogs: catalogs,
		merged:   merged,
		langs:    langs,
	}, nil
}

// T translates key into lang (falling back to English) and interpolates named {param} placeholders.
func (t *JSONTranslator) T(lang, key string, params map[string]any) string {
	normLang := normalizeLang(lang)
	dict, ok := t.merged[normLang]
	if !ok {
		dict = t.merged[FallbackLang]
	}
	msg, exists := dict[key]
	if !exists {
		return key
	}

	if len(params) == 0 || strings.IndexByte(msg, '{') < 0 {
		return msg
	}
	return interpolateParams(msg, params)
}

func interpolateParams(msg string, params map[string]any) string {
	var b strings.Builder
	b.Grow(len(msg) + len(params)*16)

	for i := 0; i < len(msg); {
		openIdx := strings.IndexByte(msg[i:], '{')
		if openIdx < 0 {
			b.WriteString(msg[i:])
			break
		}
		b.WriteString(msg[i : i+openIdx])
		start := i + openIdx + 1
		end := -1
		for j := start; j < len(msg); j++ {
			if msg[j] == '}' {
				end = j
				break
			}
			if msg[j] == '{' {
				break
			}
		}
		if end < 0 {
			b.WriteByte('{')
			i = start
			continue
		}
		if val, ok := params[msg[start:end]]; ok {
			writeParamValue(&b, val)
		} else {
			b.WriteString(msg[i+openIdx : end+1])
		}
		i = end + 1
	}
	return b.String()
}

func writeParamValue(b *strings.Builder, v any) {
	switch x := v.(type) {
	case string:
		b.WriteString(x)
	case int:
		var buf [20]byte
		b.Write(strconv.AppendInt(buf[:0], int64(x), 10))
	case int64:
		var buf [20]byte
		b.Write(strconv.AppendInt(buf[:0], x, 10))
	case float64:
		var buf [32]byte
		b.Write(strconv.AppendFloat(buf[:0], x, 'g', -1, 64))
	default:
		_, _ = fmt.Fprint(b, v)
	}
}

// AvailableLanguages returns all loaded language codes in canonical display order.
func (t *JSONTranslator) AvailableLanguages() []string {
	return slices.Clone(t.langs)
}

// Catalog returns a copy of the resolved catalog for lang merged over the English fallback.
func (t *JSONTranslator) Catalog(lang string) map[string]string {
	normLang := normalizeLang(lang)
	src, ok := t.merged[normLang]
	if !ok {
		src = t.merged[FallbackLang]
	}
	if src == nil {
		return map[string]string{}
	}
	return maps.Clone(src)
}

func normalizeLang(lang string) string {
	lang = strings.TrimSpace(lang)
	if lang == "" {
		return FallbackLang
	}
	if dot := strings.IndexAny(lang, ".@"); dot >= 0 {
		lang = lang[:dot]
	}
	lower := strings.ToLower(strings.ReplaceAll(lang, "_", "-"))
	parts := strings.Split(lower, "-")
	primary := parts[0]
	switch primary {
	case "ja", "ko", "en":
		return primary
	case "zh":
		for _, sub := range parts[1:] {
			switch sub {
			case "tw", "hk", "mo", "hant":
				return "zh-TW"
			case "cn", "sg", "hans":
				return "zh-CN"
			}
		}
		return "zh-CN"
	default:
		return primary
	}
}
