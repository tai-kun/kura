//declscope:namespace sqliteHistory

package store

import (
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"
)

func TestBuildSQLiteDSN_PropertyBasedWindowsDriveLetterNoAuthority(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(29, 2026))
	drives := []string{"C", "D", "E", "Z", "c", "f"}
	segments := []string{
		"Users", "alice", "AppData", "Local", "Kura Backup",
		"dir#1", "query?test", "100%data", "日本語フォルダ", "sub.dir",
	}
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	var checked int

	// Act & Assert
	for range 250 {
		drive := drives[rng.IntN(len(drives))]
		depth := 1 + rng.IntN(4)
		parts := make([]string, 0, depth+2)
		parts = append(parts, drive+":")
		for range depth {
			parts = append(parts, segments[rng.IntN(len(segments))])
		}
		parts = append(parts, "history.db")
		slashPath := strings.Join(parts, "/")

		dsn := formatSQLiteFileURI(slashPath, q)
		parsed, err := url.Parse(dsn)
		if err != nil {
			t.Fatalf("url.Parse(%q) failed: %v", dsn, err)
		}
		checked++

		if parsed.Scheme != "file" {
			t.Fatalf("expected scheme file, got %q for %q", parsed.Scheme, dsn)
		}
		if parsed.Host != "" {
			t.Fatalf("drive letter misinterpreted as URI authority host=%q in %q", parsed.Host, dsn)
		}
		if !strings.HasPrefix(dsn, "file:///") {
			t.Fatalf("expected triple-slash file:/// URI, got %q", dsn)
		}
		if parsed.Path != "/"+slashPath {
			t.Fatalf("decoded path = %q, want %q (dsn=%q)", parsed.Path, "/"+slashPath, dsn)
		}
		if parsed.Fragment != "" {
			t.Fatalf("hash in path leaked into URL fragment %q (dsn=%q)", parsed.Fragment, dsn)
		}
	}

	if checked < 250 {
		t.Fatalf("expected >= 250 checked cases, got %d", checked)
	}
}
