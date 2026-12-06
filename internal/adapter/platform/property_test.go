package platform

import (
	"encoding/xml"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestProperty_EscapeXMLText_RoundTripsWithoutInjection(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(12, 345))
	const alphabet = `abcdefghijklmnopqrstuvwxyz0123456789<>&"'/ -_.:`
	checked := 0

	// Act
	for range 500 {
		n := rng.IntN(40) + 1
		var b strings.Builder
		for range n {
			b.WriteByte(alphabet[rng.IntN(len(alphabet))])
		}
		raw := b.String()
		escaped, err := escapeXMLText(raw)
		if err != nil {
			t.Fatalf("escapeXMLText(%q) failed: %v", raw, err)
		}
		if strings.ContainsAny(escaped, "<>") {
			t.Fatalf("escapeXMLText(%q) leaked raw angle bracket: %q", raw, escaped)
		}
		var parsed string
		if err := xml.Unmarshal([]byte("<string>"+escaped+"</string>"), &parsed); err != nil {
			t.Fatalf("escaped XML failed to parse for %q -> %q: %v", raw, escaped, err)
		}
		if parsed != raw {
			t.Fatalf("XML round-trip mismatch: got %q, want %q", parsed, raw)
		}
		checked++
	}

	// Assert
	if checked != 500 {
		t.Fatalf("expected 500 XML escape checks, got %d", checked)
	}
}
