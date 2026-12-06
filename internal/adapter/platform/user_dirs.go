package platform

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
)

// DefaultPresetFolders returns portable fallback paths for common user directories.
func DefaultPresetFolders() []domain.PresetFolder {
	return []domain.PresetFolder{
		{ID: "docs", Path: "~/Documents"},
		{ID: "pics", Path: "~/Pictures"},
		{ID: "desk", Path: "~/Desktop"},
		{ID: "dl", Path: "~/Downloads"},
		{ID: "proj", Path: "~/Projects"},
	}
}

// ResolvePresetFolders detects OS-native user directories (such as Windows Known Folders or Linux XDG user-dirs)
// and formats paths under the home directory in portable ~/... form while keeping relocated paths absolute.
func ResolvePresetFolders() []domain.PresetFolder {
	presets := DefaultPresetFolders()
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return presets
	}
	detected := detectUserDirs(home)
	if len(detected) == 0 {
		return presets
	}
	for i := range presets {
		if resolved, ok := detected[presets[i].ID]; ok {
			presets[i].Path = compactHomePath(home, resolved, presets[i].Path)
		}
	}
	return presets
}

func compactHomePath(home, resolved, fallback string) string {
	trimmed := strings.TrimSpace(resolved)
	if trimmed == "" {
		return fallback
	}
	cleanHome := filepath.Clean(home)
	cleanResolved := filepath.Clean(trimmed)
	if cleanResolved == cleanHome {
		return fallback
	}
	rel, err := filepath.Rel(cleanHome, cleanResolved)
	if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "~/" + filepath.ToSlash(rel)
	}
	return cleanResolved
}
