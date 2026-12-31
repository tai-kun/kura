//declscope:namespace rclone

package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteGDriveRemote_ReadErrorReturnsError(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	configPath := filepath.Join(dir, "rclone.conf")
	sentinel := "[existing]\ntype = s3\n"
	if err := os.WriteFile(configPath, []byte(sentinel), 0o000); err != nil {
		t.Fatalf("write unreadable rclone.conf: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(configPath, 0o600) })

	// Act
	err := WriteGDriveRemote(configPath, "gdrive", "", "", "")

	// Assert
	if err == nil {
		t.Fatalf("expected WriteGDriveRemote to return an error when existing config cannot be read")
	}
}
