//go:build darwin

package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/tai-kun/kura/internal/core/domain"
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
	if err := os.MkdirAll(s.agentsDir, 0o755); err != nil {
		return err
	}
	desired := make(map[string]struct{}, len(jobs))
	for _, job := range jobs {
		label := "app.kura.backup." + sanitizeKey(job.ID)
		plistPath := filepath.Join(s.agentsDir, label+".plist")
		desired[label+".plist"] = struct{}{}
		if err := os.WriteFile(plistPath, []byte(renderLaunchdPlist(label, job)), 0o644); err != nil {
			return err
		}
		_ = exec.CommandContext(ctx, "launchctl", "unload", plistPath).Run()
		_ = exec.CommandContext(ctx, "launchctl", "load", "-w", plistPath).Run()
	}

	entries, _ := os.ReadDir(s.agentsDir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "app.kura.backup.") || !strings.HasSuffix(e.Name(), ".plist") {
			continue
		}
		if _, ok := desired[e.Name()]; !ok {
			p := filepath.Join(s.agentsDir, e.Name())
			_ = exec.CommandContext(ctx, "launchctl", "unload", p).Run()
			_ = os.Remove(p)
		}
	}
	return nil
}

func (s *launchdScheduler) Status(ctx context.Context, jobID string) (domain.ScheduleStatus, error) {
	label := "app.kura.backup." + sanitizeKey(jobID)
	err := exec.CommandContext(ctx, "launchctl", "list", label).Run()
	return domain.ScheduleStatus{Enabled: err == nil}, nil
}

func renderLaunchdPlist(label string, job domain.ScheduleJob) string {
	var args strings.Builder
	for _, a := range job.Command {
		fmt.Fprintf(&args, "    <string>%s</string>\n", a)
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
`, label, args.String(), interval)
}

type keychainSecretStore struct{}

func (s *keychainSecretStore) Get(ctx context.Context, key string) (string, error) {
	out, err := exec.CommandContext(ctx, "security", "find-generic-password", "-s", "app.kura.backup", "-a", key, "-w").Output()
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func (s *keychainSecretStore) Set(ctx context.Context, key, value string) error {
	return exec.CommandContext(ctx, "security", "add-generic-password", "-U", "-s", "app.kura.backup", "-a", key, "-w", value).Run()
}

func (s *keychainSecretStore) Delete(ctx context.Context, key string) error {
	return exec.CommandContext(ctx, "security", "delete-generic-password", "-s", "app.kura.backup", "-a", key).Run()
}

type darwinMountChecker struct{}

func (m *darwinMountChecker) VerifyMounted(_ context.Context, mountPoint, markerFile string) error {
	cleanMP := filepath.Clean(mountPoint)
	info, err := os.Stat(cleanMP)
	if err != nil || !info.IsDir() {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	if strings.TrimSpace(markerFile) != "" {
		if _, err := os.Stat(filepath.Join(cleanMP, markerFile)); err != nil {
			return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
		}
	}
	return nil
}

type darwinNotifier struct{}

func (n *darwinNotifier) Notify(ctx context.Context, _ domain.NotifyLevel, title, body string) error {
	script := fmt.Sprintf(`display notification %q with title %q`, body, title)
	return exec.CommandContext(ctx, "osascript", "-e", script).Run()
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

func (i *darwinAppInstaller) Mode() domain.InstallMode { return domain.InstallModeMacApp }

func (i *darwinAppInstaller) ApplyAndRestart(ctx context.Context, verifiedPackagePath string) error {
	return exec.CommandContext(ctx, "open", "-n", verifiedPackagePath).Start()
}
