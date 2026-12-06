//go:build darwin

package platform

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/tai-kun/kura/internal/core/domain"
)

const (
	darwinLaunchctlBin = "/bin/launchctl"
	darwinSecurityBin  = "/usr/bin/security"
	darwinOsascriptBin = "/usr/bin/osascript"
	darwinOpenBin      = "/usr/bin/open"
)

// NewBundle builds all macOS-native platform adapters (launchd, Keychain, Volumes, UserNotifications, flock).
func NewBundle() (*Bundle, error) {
	paths, err := ResolvePaths()
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	return &Bundle{
		Paths:            paths,
		Scheduler:        &launchdScheduler{agentsDir: filepath.Join(home, "Library", "LaunchAgents")},
		SecretStore:      &keychainSecretStore{},
		MountChecker:     &darwinMountChecker{},
		Notifier:         &darwinNotifier{},
		ProcessLocker:    &flockProcessLocker{lockDir: paths.LockDir()},
		LocaleDetector:   &envLocaleDetector{},
		ProcessInspector: &unixProcessInspector{},
		AppInstaller:     &darwinAppInstaller{},
	}, nil
}

type launchdScheduler struct {
	agentsDir string
}

func (s *launchdScheduler) Sync(ctx context.Context, jobs []domain.ScheduleJob) error {
	if err := os.MkdirAll(s.agentsDir, 0o700); err != nil {
		return err
	}
	desired := make(map[string]struct{}, len(jobs))
	for _, job := range jobs {
		label := "app.kura.backup." + sanitizeKey(job.ID)
		plistPath := filepath.Join(s.agentsDir, label+".plist")
		desired[label+".plist"] = struct{}{}
		content, err := renderLaunchdPlist(label, job)
		if err != nil {
			return err
		}
		if err := os.WriteFile(plistPath, []byte(content), 0o600); err != nil {
			return err
		}
		_ = exec.CommandContext(ctx, darwinLaunchctlBin, "unload", "--", plistPath).Run()
		_ = exec.CommandContext(ctx, darwinLaunchctlBin, "load", "-w", "--", plistPath).Run()
	}

	entries, _ := os.ReadDir(s.agentsDir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "app.kura.backup.") || !strings.HasSuffix(e.Name(), ".plist") {
			continue
		}
		if _, ok := desired[e.Name()]; !ok {
			p := filepath.Join(s.agentsDir, e.Name())
			_ = exec.CommandContext(ctx, darwinLaunchctlBin, "unload", "--", p).Run()
			_ = os.Remove(p)
		}
	}
	return nil
}

func (s *launchdScheduler) Status(ctx context.Context, jobID string) (domain.ScheduleStatus, error) {
	label := "app.kura.backup." + sanitizeKey(jobID)
	err := exec.CommandContext(ctx, darwinLaunchctlBin, "list", "--", label).Run()
	return domain.ScheduleStatus{Enabled: err == nil}, nil
}

func escapeXMLText(s string) (string, error) {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(s)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func renderLaunchdPlist(label string, job domain.ScheduleJob) (string, error) {
	escapedLabel, err := escapeXMLText(label)
	if err != nil {
		return "", err
	}
	var args strings.Builder
	for _, a := range job.Command {
		if hasControlOrNewline(a) {
			return "", fmt.Errorf("control character in launchd argument")
		}
		escaped, err := escapeXMLText(a)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&args, "    <string>%s</string>\n", escaped)
	}
	interval := 3600
	if strings.EqualFold(job.OnCalendar, "daily") {
		interval = 86400
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
%s  </array>
  <key>StartInterval</key>
  <integer>%d</integer>
  <key>RunAtLoad</key>
  <false/>
</dict>
</plist>
`, escapedLabel, args.String(), interval), nil
}

var keychainKeyRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9:._-]{0,127}$`)

type keychainSecretStore struct{}

func validateKeychainKey(key string) error {
	if !keychainKeyRe.MatchString(key) || strings.Contains(key, "..") {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "password_keyring_key"})
	}
	return nil
}

func (s *keychainSecretStore) Get(ctx context.Context, key string) (string, error) {
	if err := validateKeychainKey(key); err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, darwinSecurityBin, "find-generic-password", "-s", "app.kura.backup", "-a", key, "-w").Output() //nolint:gosec // fixed macOS security binary with allowlisted key
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	defer clear(out)
	res := strings.TrimSuffix(string(out), "\n")
	res = strings.TrimSuffix(res, "\r")
	// macOS security prints hex when a stored secret contains non-ASCII bytes or newlines.
	if decoded, ok := decodeSecurityHexIfNonPrintable(res); ok {
		defer clear(decoded)
		return string(decoded), nil
	}
	return res, nil
}

func decodeSecurityHexIfNonPrintable(s string) ([]byte, bool) {
	if len(s) < 2 || len(s)%2 != 0 {
		return nil, false
	}
	raw, err := hex.DecodeString(s)
	if err != nil {
		return nil, false
	}
	for _, b := range raw {
		if b < 0x20 || b >= 0x7f {
			return raw, true
		}
	}
	clear(raw)
	return nil, false
}

func (s *keychainSecretStore) Set(ctx context.Context, key, value string) error {
	if err := validateKeychainKey(key); err != nil {
		return err
	}
	if value == "" {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "password"})
	}
	// Pass the secret as hex via `security -i` stdin so it never appears in process argv or breaks line quoting.
	valBytes := []byte(value)
	defer clear(valBytes)
	hexVal := make([]byte, hex.EncodedLen(len(valBytes)))
	hex.Encode(hexVal, valBytes)
	defer clear(hexVal)

	var stdinBuf bytes.Buffer
	stdinBuf.WriteString("add-generic-password -U -s app.kura.backup -a ")
	stdinBuf.WriteString(key)
	stdinBuf.WriteString(" -X ")
	stdinBuf.Write(hexVal)
	stdinBuf.WriteByte('\n')
	raw := stdinBuf.Bytes()
	defer clear(raw)

	var stderrBuf bytes.Buffer
	cmd := exec.CommandContext(ctx, darwinSecurityBin, "-i") //nolint:gosec // fixed macOS security binary
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		return err
	}
	// macOS `security -i` exits 0 even when an interactive subcommand fails, reporting errors on stderr.
	if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
		return fmt.Errorf("keychain store failed: %s", msg)
	}
	return nil
}

func (s *keychainSecretStore) Delete(ctx context.Context, key string) error {
	if err := validateKeychainKey(key); err != nil {
		return err
	}
	return exec.CommandContext(ctx, darwinSecurityBin, "delete-generic-password", "-s", "app.kura.backup", "-a", key).Run()
}

type darwinMountChecker struct{}

func (m *darwinMountChecker) VerifyMounted(_ context.Context, mountPoint, markerFile string) error {
	cleanMP := filepath.Clean(mountPoint)
	info, err := os.Stat(cleanMP)
	if err != nil || !info.IsDir() {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	if cleanMP != string(filepath.Separator) {
		parentInfo, perr := os.Stat(filepath.Dir(cleanMP))
		if perr != nil {
			return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
		}
		pst, pok := parentInfo.Sys().(*syscall.Stat_t)
		if !pok || st.Dev == pst.Dev {
			return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
		}
	}
	return verifyMarkerFile(cleanMP, markerFile)
}

type darwinNotifier struct{}

func (n *darwinNotifier) Notify(ctx context.Context, _ domain.NotifyLevel, title, body string) error {
	return exec.CommandContext(ctx, darwinOsascriptBin,
		"-e", "on run argv",
		"-e", "display notification (item 1 of argv) with title (item 2 of argv)",
		"-e", "end run",
		"--", body, title,
	).Run()
}

type flockProcessLocker struct {
	lockDir string
}

func (l *flockProcessLocker) Acquire(_ context.Context, lockKey string) (func() error, error) {
	if err := os.MkdirAll(l.lockDir, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(l.lockDir, sanitizeKey(lockKey)+".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, domain.NewCodedError(domain.ErrCodeProcessLocked, map[string]any{"lock_key": lockKey})
		}
		return nil, err
	}
	return func() error {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return f.Close()
	}, nil
}

type envLocaleDetector struct{}

func (d *envLocaleDetector) Detect(context.Context) string { return detectLocaleFromEnv() }

type unixProcessInspector struct{}

func (i *unixProcessInspector) Hostname() (string, error) { return os.Hostname() }

func (i *unixProcessInspector) IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

type darwinAppInstaller struct{}

func (i *darwinAppInstaller) Mode() domain.InstallMode {
	exe, err := resolveCurrentExecutable()
	if err == nil && strings.Contains(exe, ".app/Contents/MacOS/") {
		return domain.InstallModeMacApp
	}
	return domain.InstallModeUserBinary
}

func (i *darwinAppInstaller) ApplyAndRestart(_ context.Context, verifiedPackagePath string) error {
	if !filepath.IsAbs(verifiedPackagePath) {
		return fmt.Errorf("package path must be absolute")
	}
	if strings.HasSuffix(strings.ToLower(verifiedPackagePath), ".dmg") {
		return startDetachedExecutable(darwinOpenBin, "-n", "--", verifiedPackagePath)
	}
	exe, err := resolveCurrentExecutable()
	if err != nil {
		return err
	}
	if err := atomicReplaceExecutable(exe, verifiedPackagePath); err != nil {
		return err
	}
	return startDetachedExecutable(exe)
}
