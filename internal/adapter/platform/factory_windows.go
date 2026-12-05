//go:build windows

package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/tai-kun/kura/internal/core/domain"
)

// NewBundle builds all Windows-native platform adapters (Task Scheduler, Credential Manager, Drive, Toast, LockFileEx).
func NewBundle() (*Bundle, error) {
	paths, err := ResolvePaths()
	if err != nil {
		return nil, err
	}
	cleanupOldExecutable()
	return &Bundle{
		Paths:            paths,
		Scheduler:        &winTaskScheduler{},
		SecretStore:      &winCredentialStore{},
		MountChecker:     &winMountChecker{},
		Notifier:         &winNotifier{},
		ProcessLocker:    &winProcessLocker{lockDir: paths.LockDir()},
		LocaleDetector:   &envLocaleDetector{},
		ProcessInspector: &winProcessInspector{},
		AppInstaller:     &winAppInstaller{},
	}, nil
}

type winTaskScheduler struct{}

func (s *winTaskScheduler) Sync(ctx context.Context, jobs []domain.ScheduleJob) error {
	for _, job := range jobs {
		taskName := `\Kura\` + sanitizeKey(job.ID)
		schedule := "HOURLY"
		if strings.EqualFold(job.OnCalendar, "daily") {
			schedule = "DAILY"
		}
		cmdLine := strings.Join(job.Command, " ")
		_ = exec.CommandContext(ctx, "schtasks", "/Create", "/F", "/TN", taskName, "/SC", schedule, "/TR", cmdLine).Run()
	}
	return nil
}

func (s *winTaskScheduler) Status(ctx context.Context, jobID string) (domain.ScheduleStatus, error) {
	taskName := `\Kura\` + sanitizeKey(jobID)
	err := exec.CommandContext(ctx, "schtasks", "/Query", "/TN", taskName).Run()
	return domain.ScheduleStatus{Enabled: err == nil}, nil
}

type winCredentialStore struct{}

func (s *winCredentialStore) Get(ctx context.Context, key string) (string, error) {
	ps := fmt.Sprintf(`$c = Get-StoredCredential -Target %q -ErrorAction Stop; $c.GetNetworkCredential().Password`, key)
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps).Output()
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func (s *winCredentialStore) Set(ctx context.Context, key, value string) error {
	return exec.CommandContext(ctx, "cmdkey", "/generic:"+key, "/user:kura", "/pass:"+value).Run()
}

func (s *winCredentialStore) Delete(ctx context.Context, key string) error {
	return exec.CommandContext(ctx, "cmdkey", "/delete:"+key).Run()
}

type winMountChecker struct{}

func (m *winMountChecker) VerifyMounted(_ context.Context, mountPoint, markerFile string) error {
	cleanMP := filepath.Clean(mountPoint)
	if _, err := os.Stat(cleanMP); err != nil {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	if strings.TrimSpace(markerFile) != "" {
		if _, err := os.Stat(filepath.Join(cleanMP, markerFile)); err != nil {
			return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
		}
	}
	return nil
}

type winNotifier struct{}

func (n *winNotifier) Notify(ctx context.Context, _ domain.NotifyLevel, title, body string) error {
	ps := fmt.Sprintf(`[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null; Write-Output %q`, title+": "+body)
	return exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps).Run()
}

type winProcessLocker struct {
	lockDir string
}

func (l *winProcessLocker) Acquire(_ context.Context, lockKey string) (func() error, error) {
	if err := os.MkdirAll(l.lockDir, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(l.lockDir, sanitizeKey(lockKey)+".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	ol := new(windows.Overlapped)
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, ol)
	if err != nil {
		_ = f.Close()
		return nil, domain.NewCodedError(domain.ErrCodeProcessLocked, map[string]any{"lock_key": lockKey})
	}
	return func() error {
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, ol)
		return f.Close()
	}, nil
}

type envLocaleDetector struct{}

func (d *envLocaleDetector) Detect(context.Context) string { return detectLocaleFromEnv() }

type winProcessInspector struct{}

func (i *winProcessInspector) Hostname() (string, error) { return os.Hostname() }

func (i *winProcessInspector) IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259
}

type winAppInstaller struct{}

func (i *winAppInstaller) Mode() domain.InstallMode {
	exe, err := os.Executable()
	if err == nil && strings.Contains(strings.ToLower(exe), "program files") {
		return domain.InstallModeWinInstaller
	}
	return domain.InstallModeWinPortable
}

func (i *winAppInstaller) ApplyAndRestart(ctx context.Context, verifiedPackagePath string) error {
	if i.Mode() == domain.InstallModeWinInstaller {
		return exec.CommandContext(ctx, verifiedPackagePath, "/SILENT").Start()
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	oldPath := exe + ".old"
	_ = os.Remove(oldPath)
	if err := os.Rename(exe, oldPath); err != nil {
		return err
	}
	if err := os.Rename(verifiedPackagePath, exe); err != nil {
		_ = os.Rename(oldPath, exe)
		return err
	}
	return exec.Command(exe).Start()
}

func cleanupOldExecutable() {
	if exe, err := os.Executable(); err == nil {
		_ = os.Remove(exe + ".old")
	}
}
