//go:build linux

//declscope:namespace factory

package platform

import (
	"math/rand/v2"
	"strings"
	"testing"
)

func TestProperty_EscapeSystemdArg_RejectsControlAndEscapesSpecifiers(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(12, 567))
	const safeAlpha = `abcdefghijklmnopqrstuvwxyz0123456789/._- \"%$`
	validCount, rejectedCount := 0, 0

	// Act
	for i := range 500 {
		var raw string
		var hasCtrl bool
		switch i % 5 {
		case 0:
			raw = "bad\nExecStart=/bin/sh"
			hasCtrl = true
		case 1:
			raw = "bad\x00arg"
			hasCtrl = true
		default:
			n := rng.IntN(30) + 1
			var b strings.Builder
			for range n {
				b.WriteByte(safeAlpha[rng.IntN(len(safeAlpha))])
			}
			raw = b.String()
		}

		escaped, err := escapeSystemdArg(raw)
		if hasCtrl {
			if err == nil {
				t.Fatalf("expected control char arg %q to be rejected", raw)
			}
			rejectedCount++
			continue
		}
		if err != nil {
			t.Fatalf("escapeSystemdArg(%q) failed: %v", raw, err)
		}
		validCount++
		if len(escaped) < 2 || escaped[0] != '"' || escaped[len(escaped)-1] != '"' {
			t.Fatalf("escapeSystemdArg(%q) not wrapped in double quotes: %q", raw, escaped)
		}
		inner := escaped[1 : len(escaped)-1]
		if strings.ContainsAny(inner, "\r\n\x00") {
			t.Fatalf("escapeSystemdArg(%q) leaked control chars: %q", raw, escaped)
		}
		if strings.Count(inner, "%") != 2*strings.Count(raw, "%") {
			t.Fatalf("escapeSystemdArg(%q) failed to double-escape %%: %q", raw, escaped)
		}
		if strings.Count(inner, "$") != 2*strings.Count(raw, "$") {
			t.Fatalf("escapeSystemdArg(%q) failed to double-escape $: %q", raw, escaped)
		}
	}

	// Assert
	if validCount == 0 || rejectedCount == 0 {
		t.Fatalf("vacuous escapeSystemdArg PBT: valid=%d rejected=%d", validCount, rejectedCount)
	}
}

func TestProperty_UnescapeMountInfoField_DecodesOctalEscapes(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(12, 890))
	segments := []string{"mnt", "backup", `\040`, `\011`, `\012`, `\134`, "drive-1", "My_Disk"}
	checked := 0

	// Act
	for range 500 {
		n := rng.IntN(6) + 1
		parts := make([]string, n)
		for i := range parts {
			parts[i] = segments[rng.IntN(len(segments))]
		}
		encoded := "/" + strings.Join(parts, "")
		decoded := unescapeMountInfoField(encoded)
		if strings.Contains(decoded, `\040`) || strings.Contains(decoded, `\011`) || strings.Contains(decoded, `\012`) || strings.Contains(decoded, `\134`) {
			t.Fatalf("unescapeMountInfoField(%q) left octal escape undecoded: %q", encoded, decoded)
		}
		checked++
	}

	// Assert
	if checked != 500 {
		t.Fatalf("expected 500 mountinfo unescape checks, got %d", checked)
	}
}
