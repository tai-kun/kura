package platform

import (
	"path/filepath"
	"testing"
)

func TestCompactHomePath(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "alice")

	tests := []struct {
		name     string
		resolved string
		fallback string
		want     string
	}{
		{
			name:     "standard subpath under home",
			resolved: filepath.Join(home, "Documents"),
			fallback: "~/Documents",
			want:     "~/Documents",
		},
		{
			name:     "nested subpath under home such as OneDrive",
			resolved: filepath.Join(home, "OneDrive", "Documents"),
			fallback: "~/Documents",
			want:     "~/OneDrive/Documents",
		},
		{
			name:     "localized directory name under home",
			resolved: filepath.Join(home, "ドキュメント"),
			fallback: "~/Documents",
			want:     "~/ドキュメント",
		},
		{
			name:     "relocated directory outside home stays absolute",
			resolved: filepath.Join(string(filepath.Separator), "mnt", "data", "Documents"),
			fallback: "~/Documents",
			want:     filepath.Join(string(filepath.Separator), "mnt", "data", "Documents"),
		},
		{
			name:     "home itself falls back to default",
			resolved: home,
			fallback: "~/Desktop",
			want:     "~/Desktop",
		},
		{
			name:     "empty path falls back to default",
			resolved: "   ",
			fallback: "~/Downloads",
			want:     "~/Downloads",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := compactHomePath(home, tc.resolved, tc.fallback); got != tc.want {
				t.Fatalf("compactHomePath(%q, %q, %q) = %q, want %q", home, tc.resolved, tc.fallback, got, tc.want)
			}
		})
	}
}
