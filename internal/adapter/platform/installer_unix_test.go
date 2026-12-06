//go:build linux || darwin

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicReplaceExecutable_PreservesPermissionsAndReplacesContent(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	target := filepath.Join(tmp, "kura")
	src := filepath.Join(tmp, "kura_new")
	if err := os.WriteFile(target, []byte("old-binary"), 0o750); err != nil {
		t.Fatalf("write old binary: %v", err)
	}
	if err := os.WriteFile(src, []byte("new-binary-v0.2.4"), 0o700); err != nil {
		t.Fatalf("write new binary: %v", err)
	}

	// Act
	if err := atomicReplaceExecutable(target, src); err != nil {
		t.Fatalf("atomicReplaceExecutable failed: %v", err)
	}

	// Assert
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read replaced binary: %v", err)
	}
	if string(data) != "new-binary-v0.2.4" {
		t.Fatalf("expected replaced binary content, got %q", string(data))
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat replaced binary: %v", err)
	}
	if info.Mode().Perm() != 0o750 {
		t.Fatalf("expected preserved mode 0750, got %o", info.Mode().Perm())
	}
}
