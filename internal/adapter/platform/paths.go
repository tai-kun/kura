package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

// Paths holds OS-standard directories for Kura configuration, data, logs, and runtime state.
type Paths struct {
	ConfigDir  string
	DataDir    string
	StateDir   string
	RuntimeDir string
}

// ResolvePaths computes OS-standard Kura directories following XDG / macOS / Windows conventions.
func ResolvePaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}

	switch runtime.GOOS {
	case "darwin":
		appSupport := filepath.Join(home, "Library", "Application Support", "kura")
		return Paths{
			ConfigDir:  appSupport,
			DataDir:    appSupport,
			StateDir:   filepath.Join(home, "Library", "Logs", "kura"),
			RuntimeDir: filepath.Join(home, "Library", "Caches", "kura", "runtime"),
		}, nil
	case "windows":
		appData := os.Getenv("AppData")
		if appData == "" {
			appData = filepath.Join(home, "AppData", "Roaming")
		}
		localAppData := os.Getenv("LocalAppData")
		if localAppData == "" {
			localAppData = filepath.Join(home, "AppData", "Local")
		}
		return Paths{
			ConfigDir:  filepath.Join(appData, "kura"),
			DataDir:    filepath.Join(localAppData, "kura"),
			StateDir:   filepath.Join(localAppData, "kura", "logs"),
			RuntimeDir: filepath.Join(localAppData, "kura", "runtime"),
		}, nil
	default:
		cfgBase := os.Getenv("XDG_CONFIG_HOME")
		if cfgBase == "" {
			cfgBase = filepath.Join(home, ".config")
		}
		dataBase := os.Getenv("XDG_DATA_HOME")
		if dataBase == "" {
			dataBase = filepath.Join(home, ".local", "share")
		}
		stateBase := os.Getenv("XDG_STATE_HOME")
		if stateBase == "" {
			stateBase = filepath.Join(home, ".local", "state")
		}
		runtimeBase := os.Getenv("XDG_RUNTIME_DIR")
		if runtimeBase == "" {
			runtimeBase = filepath.Join(os.TempDir(), fmt.Sprintf("kura-%d", os.Getuid()))
		} else {
			runtimeBase = filepath.Join(runtimeBase, "kura")
		}
		return Paths{
			ConfigDir:  filepath.Join(cfgBase, "kura"),
			DataDir:    filepath.Join(dataBase, "kura"),
			StateDir:   filepath.Join(stateBase, "kura"),
			RuntimeDir: runtimeBase,
		}, nil
	}
}

func (p Paths) ConfigFile() string       { return filepath.Join(p.ConfigDir, "config.toml") }
func (p Paths) RcloneConfigFile() string { return filepath.Join(p.ConfigDir, "rclone.conf") }
func (p Paths) HistoryDBFile() string    { return filepath.Join(p.DataDir, "history.db") }
func (p Paths) LogsDir() string          { return filepath.Join(p.StateDir, "logs") }
func (p Paths) LockDir() string          { return filepath.Join(p.RuntimeDir, "locks") }
func (p Paths) MountRoot() string        { return filepath.Join(p.RuntimeDir, "mounts") }
func (p Paths) UpgradeDir() string       { return filepath.Join(p.DataDir, "upgrades") }

// Bundle aggregates all OS-specific port implementations constructed for the current platform.
type Bundle struct {
	Paths            Paths
	Scheduler        port.Scheduler
	SecretStore      port.SecretStore
	MountChecker     port.MountChecker
	Notifier         port.Notifier
	ProcessLocker    port.ProcessLocker
	LocaleDetector   port.LocaleDetector
	ProcessInspector port.ProcessInspector
	AppInstaller     port.AppInstaller
}

//declscope:shared // shared locale detection helper used by OS factories
func detectLocaleFromEnv() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		val := strings.TrimSpace(os.Getenv(key))
		if val == "" || strings.EqualFold(val, "C") || strings.EqualFold(val, "POSIX") {
			continue
		}
		if dot := strings.IndexAny(val, ".@"); dot >= 0 {
			val = val[:dot]
		}
		lower := strings.ToLower(strings.ReplaceAll(val, "_", "-"))
		parts := strings.Split(lower, "-")
		switch parts[0] {
		case "ja", "ko", "en":
			return parts[0]
		case "zh":
			for _, sub := range parts[1:] {
				switch sub {
				case "tw", "hk", "mo", "hant":
					return "zh-TW"
				case "cn", "sg", "hans":
					return "zh-CN"
				}
			}
			return "zh-CN"
		}
	}
	return "en"
}

//declscope:shared // shared unit/lock key sanitizer used by OS factories
func sanitizeKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

//declscope:shared // shared marker file verification confined via os.OpenRoot across OS factories
func verifyMarkerFile(cleanMP, markerFile string) error {
	trimmed := strings.TrimSpace(markerFile)
	if trimmed == "" {
		return nil
	}
	if !filepath.IsLocal(trimmed) {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	root, err := os.OpenRoot(cleanMP)
	if err != nil {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat(trimmed)
	if err != nil || !info.Mode().IsRegular() {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	return nil
}

//declscope:shared // shared control-character check used by OS factories
func hasControlOrNewline(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
