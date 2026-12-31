package engine

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLimitedBuffer_ConcurrentWriteAndRead(t *testing.T) {
	// Arrange
	buf := newLimitedBuffer(1024)
	payload := []byte("0123456789abcdef")

	// Act
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				_, _ = buf.Write(payload)
			}
		}()
	}
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				_ = buf.String()
				_ = buf.Bytes()
				_ = buf.Len()
				_ = buf.Truncated()
			}
		}()
	}
	wg.Wait()

	// Assert
	if buf.Len() == 0 {
		t.Fatalf("expected buffer to contain written bytes")
	}
}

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

func TestParseFastRFC3339UTC_RejectsInvalidCalendarDates(t *testing.T) {
	// Arrange
	invalidDates := []string{
		"2026-02-31T00:00:00Z",
		"2026-04-31T12:00:00Z",
		"2025-02-29T00:00:00Z",
		"2026-06-31T23:59:59Z",
	}

	// Act & Assert
	for _, raw := range invalidDates {
		if got, ok := parseFastRFC3339UTC([]byte(raw)); ok {
			t.Fatalf("expected %q to be rejected, but got %s", raw, got.Format("2006-01-02T15:04:05Z"))
		}
	}
}
