package i18n

import "testing"

func BenchmarkTranslateWithParams(b *testing.B) {
	tr, err := NewEmbeddedTranslator()
	if err != nil {
		b.Fatalf("NewEmbeddedTranslator failed: %v", err)
	}
	paramsSingle := map[string]any{"mount_point": "/mnt/backup"}
	paramsMulti := map[string]any{
		"profile": "work-main",
		"target":  "gdrive",
		"detail":  "network timeout",
	}

	b.Run("SingleParam", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var sink string
		for range b.N {
			sink = tr.T("ja_JP.UTF-8", "error.target.unmounted", paramsSingle)
		}
		_ = sink
	})

	b.Run("MultiParam", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		var sink string
		for range b.N {
			sink = tr.T("en", "notify.backup.failed.body", paramsMulti)
		}
		_ = sink
	})
}

func BenchmarkCatalog(b *testing.B) {
	tr, err := NewEmbeddedTranslator()
	if err != nil {
		b.Fatalf("NewEmbeddedTranslator failed: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cat := tr.Catalog("ja_JP.UTF-8")
		if len(cat) == 0 {
			b.Fatalf("expected non-empty catalog")
		}
	}
}
