//go:build linux

package platform

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/tai-kun/kura/internal/core/domain"
)

// NewBundle builds all Linux-native platform adapters (systemd, SecretService, mountinfo, D-Bus, flock).
func NewBundle() (*Bundle, error) {
	paths, err := ResolvePaths()
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	return &Bundle{
		Paths:            paths,
		Scheduler:        &systemdScheduler{unitDir: filepath.Join(home, ".config", "systemd", "user")},
		SecretStore:      &secretServiceStore{},
		MountChecker:     &linuxMountChecker{mountInfoPath: "/proc/self/mountinfo"},
		Notifier:         &dbusNotifier{},
		ProcessLocker:    &flockProcessLocker{lockDir: paths.LockDir()},
		LocaleDetector:   &envLocaleDetector{},
		ProcessInspector: &unixProcessInspector{},
		AppInstaller:     &linuxAppInstaller{},
	}, nil
}

type systemdScheduler struct {
	unitDir string
}

func (s *systemdScheduler) Sync(ctx context.Context, jobs []domain.ScheduleJob) error {
	if err := os.MkdirAll(s.unitDir, 0o755); err != nil {
		return err
	}

	desired := make(map[string]struct{}, len(jobs))
	for _, job := range jobs {
		unitBase := "kura-" + sanitizeKey(job.ID)
		desired[unitBase] = struct{}{}

		serviceContent := renderSystemdService(job)
		timerContent := renderSystemdTimer(job)

		if err := os.WriteFile(filepath.Join(s.unitDir, unitBase+".service"), []byte(serviceContent), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.unitDir, unitBase+".timer"), []byte(timerContent), 0o644); err != nil {
			return err
		}
	}

	entries, _ := os.ReadDir(s.unitDir)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "kura-") {
			continue
		}
		base := strings.TrimSuffix(strings.TrimSuffix(name, ".service"), ".timer")
		if _, ok := desired[base]; !ok {
			if strings.HasSuffix(name, ".timer") {
				_ = exec.CommandContext(ctx, "systemctl", "--user", "disable", "--now", name).Run()
			}
			_ = os.Remove(filepath.Join(s.unitDir, name))
		}
	}

	if _, err := exec.LookPath("systemctl"); err == nil {
		_ = exec.CommandContext(ctx, "systemctl", "--user", "daemon-reload").Run()
		for base := range desired {
			_ = exec.CommandContext(ctx, "systemctl", "--user", "enable", "--now", base+".timer").Run()
		}
	}
	return nil
}

func (s *systemdScheduler) Status(ctx context.Context, jobID string) (domain.ScheduleStatus, error) {
	unit := "kura-" + sanitizeKey(jobID) + ".timer"
	if _, err := exec.LookPath("systemctl"); err != nil {
		return domain.ScheduleStatus{}, nil //nolint:nilerr // systemctl non-zero indicates inactive timer
	}
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "is-enabled", unit).Output()
	enabled := err == nil && strings.TrimSpace(string(out)) == "enabled"
	return domain.ScheduleStatus{Enabled: enabled}, nil
}

func renderSystemdService(job domain.ScheduleJob) string {
	quoted := make([]string, len(job.Command))
	for i, arg := range job.Command {
		quoted[i] = fmt.Sprintf("%q", arg)
	}
	return fmt.Sprintf("[Unit]\nDescription=Kura Backup Job (%s)\n\n[Service]\nType=oneshot\nExecStart=%s\n",
		job.ID, strings.Join(quoted, " "))
}

func renderSystemdTimer(job domain.ScheduleJob) string {
	persistent := "true"
	if !job.Persistent {
		persistent = "false"
	}
	return fmt.Sprintf("[Unit]\nDescription=Kura Schedule Timer (%s)\n\n[Timer]\nOnCalendar=%s\nPersistent=%s\n\n[Install]\nWantedBy=timers.target\n",
		job.ID, job.OnCalendar, persistent)
}

type secretServiceStore struct{}

func (s *secretServiceStore) Get(ctx context.Context, key string) (string, error) {
	cmd := exec.CommandContext(ctx, "secret-tool", "lookup", "application", "app.kura.backup", "key", key)
	out, err := cmd.Output()
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func (s *secretServiceStore) Set(ctx context.Context, key, value string) error {
	cmd := exec.CommandContext(ctx, "secret-tool", "store", "--label", "Kura: "+key, "application", "app.kura.backup", "key", key)
	cmd.Stdin = strings.NewReader(value)
	return cmd.Run()
}

func (s *secretServiceStore) Delete(ctx context.Context, key string) error {
	return exec.CommandContext(ctx, "secret-tool", "clear", "application", "app.kura.backup", "key", key).Run()
}

type linuxMountChecker struct {
	mountInfoPath string
}

func (m *linuxMountChecker) VerifyMounted(_ context.Context, mountPoint, markerFile string) error {
	cleanMP := filepath.Clean(mountPoint)
	mounted, err := isMountPointInMountInfo(m.mountInfoPath, cleanMP)
	if err != nil || !mounted {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	if strings.TrimSpace(markerFile) != "" {
		markerPath := filepath.Join(cleanMP, markerFile)
		if _, err := os.Stat(markerPath); err != nil {
			return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
		}
	}
	return nil
}

func isMountPointInMountInfo(path, targetMountPoint string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		// mountinfo field 5 (index 4) is the mount point with octal escapes such as \040 for spaces.
		if len(fields) < 5 {
			continue
		}
		mp := unescapeMountInfoField(fields[4])
		if filepath.Clean(mp) == targetMountPoint {
			return true, nil
		}
	}
	return false, sc.Err()
}

func unescapeMountInfoField(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

type dbusNotifier struct{}

func (n *dbusNotifier) Notify(ctx context.Context, level domain.NotifyLevel, title, body string) error {
	urgency := "normal"
	switch level {
	case domain.NotifyLevelError:
		urgency = "critical"
	case domain.NotifyLevelInfo:
		urgency = "low"
	}
	if _, err := exec.LookPath("notify-send"); err == nil {
		return exec.CommandContext(ctx, "notify-send", "-a", "Kura", "-u", urgency, title, body).Run()
	}
	return nil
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

type linuxAppInstaller struct{}

func (i *linuxAppInstaller) Mode() domain.InstallMode {
	exe, err := os.Executable()
	if err == nil {
		if out, err := exec.Command("dpkg", "-S", exe).CombinedOutput(); err == nil && bytes.Contains(out, []byte("kura")) {
			return domain.InstallModeDebPackage
		}
	}
	return domain.InstallModeUserBinary
}

func (i *linuxAppInstaller) ApplyAndRestart(ctx context.Context, verifiedPackagePath string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if i.Mode() == domain.InstallModeDebPackage || strings.HasSuffix(verifiedPackagePath, ".deb") {
		if err := exec.CommandContext(ctx, "pkexec", "apt-get", "install", "-y", verifiedPackagePath).Run(); err != nil {
			return err
		}
	} else {
		if err := atomicReplaceExecutable(exe, verifiedPackagePath); err != nil {
			return err
		}
	}
	cmd := exec.Command(exe)
	return cmd.Start()
}

func atomicReplaceExecutable(targetExe, srcPath string) error {
	dir := filepath.Dir(targetExe)
	tmp, err := os.CreateTemp(dir, ".kura-upgrade-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	in, err := os.Open(srcPath)
	if err != nil {
		_ = tmp.Close()
		return err
	}
	defer func() { _ = in.Close() }()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, targetExe)
}
