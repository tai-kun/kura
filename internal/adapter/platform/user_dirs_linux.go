//go:build linux

package platform

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

func detectUserDirs(home string) map[string]string {
	cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfgHome == "" {
		cfgHome = filepath.Join(home, ".config")
	}
	root, err := os.OpenRoot(cfgHome)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile("user-dirs.dirs")
	if err != nil {
		return nil
	}
	return parseXDGUserDirs(string(data), home)
}

func parseXDGUserDirs(content, home string) map[string]string {
	keyToID := map[string]string{
		"XDG_DOCUMENTS_DIR": "docs",
		"XDG_PICTURES_DIR":  "pics",
		"XDG_DESKTOP_DIR":   "desk",
		"XDG_DOWNLOAD_DIR":  "dl",
	}
	result := make(map[string]string, len(keyToID))
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, rawVal, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		id, tracked := keyToID[strings.TrimSpace(key)]
		if !tracked {
			continue
		}
		val := strings.TrimSpace(rawVal)
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			val = val[1 : len(val)-1]
			val = strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\$`, `$`).Replace(val)
		}
		if val == "$HOME" || val == "${HOME}" {
			continue
		}
		switch {
		case strings.HasPrefix(val, "$HOME/"):
			val = filepath.Join(home, val[len("$HOME/"):])
		case strings.HasPrefix(val, "${HOME}/"):
			val = filepath.Join(home, val[len("${HOME}/"):])
		}
		if !filepath.IsAbs(val) {
			continue
		}
		result[id] = filepath.Clean(val)
	}
	return result
}
