//declscope:namespace restic

package engine

import (
	"bytes"
	"fmt"
	"testing"
)

func buildBenchListFilesNDJSON(count int) []byte {
	var buf bytes.Buffer
	buf.Grow(count * 160)
	buf.WriteString(`{"struct_type":"snapshot","id":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}` + "\n")
	for i := range count {
		fmt.Fprintf(&buf,
			`{"struct_type":"node","name":"file_%05d.txt","type":"file","path":"/home/user/projects/app/dir_%02d/file_%05d.txt","size":%d,"mtime":"2026-01-15T10:20:30Z","mode":420}`+"\n",
			i, i%50, i, 1024+i*13,
		)
	}
	return buf.Bytes()
}

func buildBenchDiffJSON(count int) []byte {
	var buf bytes.Buffer
	buf.Grow(count * 110)
	for i := range count {
		mod := "M"
		switch i % 3 {
		case 0:
			mod = "+"
		case 1:
			mod = "-"
		}
		fmt.Fprintf(&buf,
			`{"message_type":"change","path":"/home/user/projects/app/dir_%02d/file_%05d.txt","modifier":"%s","size_diff":%d}`+"\n",
			i%50, i, mod, (i%500)-200,
		)
	}
	buf.WriteString(`{"message_type":"statistics","source_snapshot":"aaa11111","target_snapshot":"bbb22222"}` + "\n")
	return buf.Bytes()
}

func BenchmarkParseListFilesNDJSON(b *testing.B) {
	data := buildBenchListFilesNDJSON(2000)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		entries := parseListFilesNDJSON(data)
		if len(entries) != 2000 {
			b.Fatalf("expected 2000 entries, got %d", len(entries))
		}
	}
}

func BenchmarkParseDiffJSON(b *testing.B) {
	data := buildBenchDiffJSON(2000)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		entries := parseDiffJSON(data)
		if len(entries) != 2000 {
			b.Fatalf("expected 2000 entries, got %d", len(entries))
		}
	}
}
