//go:build linux && !headless

package wailsapp

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const linuxDesktopAppID = "app.kura.backup"

func ensureLinuxDesktopIcon(iconPNG []byte) {
	if len(iconPNG) == 0 {
		return
	}
	dataHome := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if dataHome == "" {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	execPath, err := os.Executable()
	if err != nil || strings.TrimSpace(execPath) == "" {
		execPath = "kura"
	}
	installLinuxDesktopIcon(dataHome, execPath, iconPNG)
}

func installLinuxDesktopIcon(dataHome, execPath string, iconPNG []byte) {
	iconDir := filepath.Join(dataHome, "icons", "hicolor", "512x512", "apps")
	if err := os.MkdirAll(iconDir, 0o750); err == nil {
		if root, err := os.OpenRoot(iconDir); err == nil {
			defer func() { _ = root.Close() }()
			iconName := linuxDesktopAppID + ".png"
			existing, readErr := root.ReadFile(iconName)
			if readErr != nil || !bytes.Equal(existing, iconPNG) {
				_ = root.WriteFile(iconName, iconPNG, 0o600)
			}
		}
	}

	if _, err := os.Stat(filepath.Join("/usr/share/applications", linuxDesktopAppID+".desktop")); err == nil {
		return
	}
	appsDir := filepath.Join(dataHome, "applications")
	if err := os.MkdirAll(appsDir, 0o750); err != nil {
		return
	}
	appsRoot, err := os.OpenRoot(appsDir)
	if err != nil {
		return
	}
	defer func() { _ = appsRoot.Close() }()

	desktopName := linuxDesktopAppID + ".desktop"
	if _, err := appsRoot.Stat(desktopName); err == nil {
		return
	}
	escapedExec := strings.ReplaceAll(execPath, `"`, `\"`)
	if strings.ContainsAny(escapedExec, " \t") {
		escapedExec = `"` + escapedExec + `"`
	}
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Kura
Comment=Local-first encrypted desktop backup
Exec=%s
Icon=%s
Terminal=false
Categories=Utility;System;Archiving;
StartupWMClass=%s
SingleMainWindow=true
StartupNotify=true
`, escapedExec, linuxDesktopAppID, linuxDesktopAppID)
	_ = appsRoot.WriteFile(desktopName, []byte(entry), 0o600)
}
