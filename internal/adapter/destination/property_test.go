package destination

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"testing"
)

func TestProperty_LocalProviderValidateOptions(t *testing.T) {
	// Arrange
	provider := NewLocalProvider(nil)
	tmp := t.TempDir()
	mountDir := filepath.Join(tmp, "drive")
	rng := rand.New(rand.NewPCG(12, 1212))
	validCount, invalidCount := 0, 0

	// Act
	for i := range 500 {
		var opts map[string]any
		var shouldAccept bool
		switch rng.IntN(8) {
		case 0:
			opts = map[string]any{
				"repo_path":   filepath.Join(mountDir, fmt.Sprintf("repo-%d", i)),
				"mount_point": mountDir,
				"marker_file": ".kura-target",
			}
			shouldAccept = true
		case 1:
			opts = map[string]any{
				"repo_path": filepath.Join(tmp, fmt.Sprintf("plain-repo-%d", i)),
			}
			shouldAccept = true
		case 2:
			opts = map[string]any{"repo_path": "s3:https://evil.example/bucket"}
			shouldAccept = false
		case 3:
			opts = map[string]any{"repo_path": "relative/repo"}
			shouldAccept = false
		case 4:
			opts = map[string]any{
				"repo_path":   filepath.Join(tmp, "outside"),
				"mount_point": mountDir,
			}
			shouldAccept = false
		case 5:
			opts = map[string]any{
				"repo_path":   filepath.Join(mountDir, "repo"),
				"mount_point": "/",
			}
			shouldAccept = false
		case 6:
			opts = map[string]any{
				"repo_path":   filepath.Join(mountDir, "repo"),
				"mount_point": mountDir,
				"marker_file": "../escape",
			}
			shouldAccept = false
		default:
			opts = map[string]any{"repo_path": filepath.Join(tmp, "bad\x00repo")}
			shouldAccept = false
		}

		err := provider.ValidateOptions(opts)
		if shouldAccept {
			if err != nil {
				t.Fatalf("expected valid options %+v to pass, got %v", opts, err)
			}
			validCount++
		} else {
			if err == nil {
				t.Fatalf("expected invalid options %+v to be rejected", opts)
			}
			invalidCount++
		}
	}

	// Assert
	if validCount == 0 || invalidCount == 0 {
		t.Fatalf("vacuous LocalProvider.ValidateOptions PBT: valid=%d invalid=%d", validCount, invalidCount)
	}
}
