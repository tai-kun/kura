package usecase

import (
	"fmt"
	"strings"
	"testing"
)

func buildSampleDiagnosticLog(lines int, withSecrets bool) string {
	var b strings.Builder
	b.Grow(lines * 96)
	for i := range lines {
		if withSecrets && i%100 == 0 {
			fmt.Fprintf(&b, `{"ts":"2026-12-06T00:00:00Z","level":"info","msg":"sync","access_token":"ya29.secret-%d","path":"/home/alice/projects/kura/file-%d.go"}`+"\n", i, i)
		} else {
			fmt.Fprintf(&b, `{"ts":"2026-12-06T00:00:00Z","level":"info","msg":"scanned file","path":"/home/alice/projects/kura/file-%d.go","bytes":4096}`+"\n", i)
		}
	}
	return b.String()
}

func BenchmarkRedactDiagnosticText_CleanLines(b *testing.B) {
	input := buildSampleDiagnosticLog(1000, false)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = RedactDiagnosticText(input, true, "/home/alice", "alice")
	}
}

func BenchmarkRedactDiagnosticText_MixedSecrets(b *testing.B) {
	input := buildSampleDiagnosticLog(1000, true)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = RedactDiagnosticText(input, true, "/home/alice", "alice")
	}
}

func BenchmarkRedactDiagnosticText_CleanNoAnonymize(b *testing.B) {
	input := buildSampleDiagnosticLog(1000, false)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = RedactDiagnosticText(input, false, "", "")
	}
}
