//go:build windows

package platform

import (
	"strings"

	"golang.org/x/sys/windows"
)

func detectUserDirs(_ string) map[string]string {
	known := []struct {
		id       string
		folderID *windows.KNOWNFOLDERID
	}{
		{id: "docs", folderID: windows.FOLDERID_Documents},
		{id: "pics", folderID: windows.FOLDERID_Pictures},
		{id: "desk", folderID: windows.FOLDERID_Desktop},
		{id: "dl", folderID: windows.FOLDERID_Downloads},
	}
	result := make(map[string]string, len(known))
	for _, entry := range known {
		if p, err := windows.KnownFolderPath(entry.folderID, windows.KF_FLAG_DEFAULT); err == nil && strings.TrimSpace(p) != "" {
			result[entry.id] = p
		}
	}
	return result
}
