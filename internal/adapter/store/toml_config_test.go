//declscope:namespace tomlConfig

package store

import (
	"math/rand/v2"
	"strings"
	"testing"
)

func TestCheckTOMLNestingDepth_PropertyBasedGuard(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(12, 2026))
	const maxDepth = 16
	var accepted, rejected int

	// Act & Assert
	for i := range 300 {
		var b strings.Builder
		switch i % 4 {
		case 0:
			b.WriteString("s = \"\"\"multiline \" with [ [ [ and \\\"\\\"\\\" inside\"\"\"\n")
		case 1:
			b.WriteString("s = '''literal ' with { { { and [[ inside'''\n")
		case 2:
			b.WriteString("# comment with [[[[[[[[[[[[[[[[[[[[[[[\n")
		case 3:
			b.WriteString("s = \"basic \\\" [ [ [ { { {\"\n")
		}

		var depth int
		shouldReject := i%2 == 0
		if shouldReject {
			depth = maxDepth + 1 + rng.IntN(20)
		} else {
			depth = 1 + rng.IntN(maxDepth)
		}

		openCh, closeCh := byte('['), byte(']')
		if rng.IntN(2) == 1 {
			openCh, closeCh = '{', '}'
		}
		b.WriteString("v = ")
		for range depth {
			b.WriteByte(openCh)
		}
		for range depth {
			b.WriteByte(closeCh)
		}

		err := checkTOMLNestingDepth([]byte(b.String()), maxDepth)
		if shouldReject {
			if err == nil {
				t.Fatalf("case %d (depth=%d > %d): expected error, got nil", i, depth, maxDepth)
			}
			rejected++
		} else {
			if err != nil {
				t.Fatalf("case %d (depth=%d <= %d): unexpected error: %v", i, depth, maxDepth, err)
			}
			accepted++
		}
	}

	if accepted < 100 || rejected < 100 {
		t.Fatalf("expected >= 100 accepted and >= 100 rejected, got accepted=%d rejected=%d", accepted, rejected)
	}
}
