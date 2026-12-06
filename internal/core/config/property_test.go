package config

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestProperty_CircularBackupDetection(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	srcBase := filepath.Join(tmp, "src")
	extBase := filepath.Join(tmp, "external")
	if err := os.MkdirAll(srcBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(extBase, 0o700); err != nil {
		t.Fatal(err)
	}
	symlinkToSrc := filepath.Join(tmp, "src-link")
	if err := os.Symlink(srcBase, symlinkToSrc); err != nil {
		t.Fatal(err)
	}

	rng := rand.New(rand.NewPCG(26, 2026))
	validCount, rejectedCount := 0, 0

	// Act
	for i := range 350 {
		var repoPath string
		var shouldReject bool
		switch rng.IntN(5) {
		case 0:
			repoPath = srcBase
			shouldReject = true
		case 1:
			repoPath = filepath.Join(srcBase, fmt.Sprintf("nested-%d/repo", i))
			shouldReject = true
		case 2:
			repoPath = filepath.Join(symlinkToSrc, fmt.Sprintf("via-link-%d", i))
			shouldReject = true
		default:
			repoPath = filepath.Join(extBase, fmt.Sprintf("repo-%d", i))
			shouldReject = false
		}
		p := NewLocalFirstProfile("work", "Work", []string{srcBase}, repoPath, "", "")
		err := ValidateProfile(p, nil)
		if shouldReject {
			if domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
				t.Fatalf("expected circular backup rejection for repo=%q src=%q, got %v", repoPath, srcBase, err)
			}
			rejectedCount++
		} else {
			if err != nil {
				t.Fatalf("expected non-circular repo=%q to validate, got %v", repoPath, err)
			}
			validCount++
		}
	}

	// Assert
	if validCount == 0 || rejectedCount == 0 {
		t.Fatalf("vacuous circular backup PBT: valid=%d rejected=%d", validCount, rejectedCount)
	}
}
