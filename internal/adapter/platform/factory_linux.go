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

func resolveSystemBin(candidates ...string) (string, error) {
	for _, p := range candidates {
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("system binary not found: %s", strings.Join(candidates, ", "))
}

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
	if err := os.MkdirAll(s.unitDir, 0o700); err != nil {
		return err
	}

	desired := make(map[string]struct{}, len(jobs))
	for _, job := range jobs {
		unitBase := "kura-" + sanitizeKey(job.ID)
		desired[unitBase] = struct{}{}

		serviceContent, err := renderSystemdService(job)
		if err != nil {
			return err
		}
		timerContent, err := renderSystemdTimer(job)
		if err != nil {
			return err
		}

		if err := os.WriteFile(filepath.Join(s.unitDir, unitBase+".service"), []byte(serviceContent), 0o600); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.unitDir, unitBase+".timer"), []byte(timerContent), 0o600); err != nil {
			return err
		}
	}

	systemctlBin, systemctlErr := resolveSystemBin("/usr/bin/systemctl", "/bin/systemctl")

	entries, _ := os.ReadDir(s.unitDir)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "kura-") {
			continue
		}
		base := strings.TrimSuffix(strings.TrimSuffix(name, ".service"), ".timer")
		if _, ok := desired[base]; !ok {
			if strings.HasSuffix(name, ".timer") && systemctlErr == nil {
				_ = exec.CommandContext(ctx, systemctlBin, "--user", "disable", "--now", "--", name).Run() //nolint:gosec // fixed system systemctl with -- separator
			}
			_ = os.Remove(filepath.Join(s.unitDir, name))
		}
	}

	if systemctlErr == nil {
		_ = exec.CommandContext(ctx, systemctlBin, "--user", "daemon-reload").Run() //nolint:gosec // fixed system systemctl
		for base := range desired {
			_ = exec.CommandContext(ctx, systemctlBin, "--user", "enable", "--now", "--", base+".timer").Run() //nolint:gosec // fixed system systemctl with sanitized unit name
		}
	}
	return nil
}

func (s *systemdScheduler) Status(ctx context.Context, jobID string) (domain.ScheduleStatus, error) {
	unit := "kura-" + sanitizeKey(jobID) + ".timer"
	systemctlBin, err := resolveSystemBin("/usr/bin/systemctl", "/bin/systemctl")
	if err != nil {
		return domain.ScheduleStatus{}, nil //nolint:nilerr // missing systemctl indicates inactive timer
	}
	out, err := exec.CommandContext(ctx, systemctlBin, "--user", "is-enabled", "--", unit).Output() //nolint:gosec // fixed system systemctl with sanitized unit name
	enabled := err == nil && strings.TrimSpace(string(out)) == "enabled"
	return domain.ScheduleStatus{Enabled: enabled}, nil
}

func escapeSystemdArg(arg string) (string, error) {
	if hasControlOrNewline(arg) {
		return "", fmt.Errorf("control character in systemd command argument")
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(arg); i++ {
		switch arg[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '%':
			b.WriteString("%%")
		case '$':
			b.WriteString("$$")
		default:
			b.WriteByte(arg[i])
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

func escapeSystemdValue(s string) (string, error) {
	if hasControlOrNewline(s) {
		return "", fmt.Errorf("control character in systemd unit value")
	}
	return strings.ReplaceAll(s, "%", "%%"), nil
}

func renderSystemdService(job domain.ScheduleJob) (string, error) {
	if len(job.Command) == 0 {
		return "", fmt.Errorf("empty command for systemd service")
	}
	descID, err := escapeSystemdValue(job.ID)
	if err != nil {
		return "", err
	}
	quoted := make([]string, len(job.Command))
	for i, arg := range job.Command {
		q, err := escapeSystemdArg(arg)
		if err != nil {
			return "", err
		}
		quoted[i] = q
	}
	return fmt.Sprintf("[Unit]\nDescription=Kura Backup Job (%s)\n\n[Service]\nType=oneshot\nExecStart=%s\n",
		descID, strings.Join(quoted, " ")), nil
}

func renderSystemdTimer(job domain.ScheduleJob) (string, error) {
	descID, err := escapeSystemdValue(job.ID)
	if err != nil {
		return "", err
	}
	if hasControlOrNewline(job.OnCalendar) || strings.ContainsAny(job.OnCalendar, "[]") {
		return "", fmt.Errorf("invalid OnCalendar value")
	}
	persistent := "true"
	if !job.Persistent {
		persistent = "false"
	}
	return fmt.Sprintf("[Unit]\nDescription=Kura Schedule Timer (%s)\n\n[Timer]\nOnCalendar=%s\nPersistent=%s\n\n[Install]\nWantedBy=timers.target\n",
		descID, job.OnCalendar, persistent), nil
}

type secretServiceStore struct{}

func (s *secretServiceStore) Get(ctx context.Context, key string) (string, error) {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return "", domain.NewCodedError(domain.ErrCodeSecretNotFound, map[string]any{"key": key})
	}
	bin, err := resolveSystemBin("/usr/bin/secret-tool", "/bin/secret-tool")
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	cmd := exec.CommandContext(ctx, bin, "lookup", "--", "application", "app.kura.backup", "key", key) //nolint:gosec // fixed system secret-tool with -- separator
	out, err := cmd.Output()
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	defer clear(out)
	return strings.TrimRight(string(out), "\r\n"), nil
}

func (s *secretServiceStore) Set(ctx context.Context, key, value string) error {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "password_keyring_key"})
	}
	bin, err := resolveSystemBin("/usr/bin/secret-tool", "/bin/secret-tool")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, "store", "--label=Kura: "+key, "--", "application", "app.kura.backup", "key", key) //nolint:gosec // fixed system secret-tool with stdin secret and -- separator
	valBytes := []byte(value)
	defer clear(valBytes)
	cmd.Stdin = bytes.NewReader(valBytes)
	return cmd.Run()
}

func (s *secretServiceStore) Delete(ctx context.Context, key string) error {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "password_keyring_key"})
	}
	bin, err := resolveSystemBin("/usr/bin/secret-tool", "/bin/secret-tool")
	if err != nil {
		return err
	}
	return exec.CommandContext(ctx, bin, "clear", "--", "application", "app.kura.backup", "key", key).Run() //nolint:gosec // fixed system secret-tool with -- separator
}

type linuxMountChecker struct {
	mountInfoPath string
}

func (m *linuxMountChecker) VerifyMounted(_ context.Context, mountPoint, markerFile string) error {
	cleanMP := filepath.Clean(mountPoint)
	if resolved, err := filepath.EvalSymlinks(cleanMP); err == nil {
		cleanMP = resolved
	}
	mounted, err := isMountPointInMountInfo(m.mountInfoPath, cleanMP)
	if err != nil || !mounted {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	return verifyMarkerFile(cleanMP, markerFile)
}

func isMountPointInMountInfo(path, targetMountPoint string) (bool, error) {
	f, err := os.Open(path) //nolint:gosec // internal /proc/self/mountinfo or test fixture path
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
	if bin, err := resolveSystemBin("/usr/bin/notify-send", "/bin/notify-send"); err == nil {
		return exec.CommandContext(ctx, bin, "-a", "Kura", "-u", urgency, "--", title, body).Run() //nolint:gosec // fixed system notify-send with -- separator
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
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // sanitized lock key inside user-private lockDir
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
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = resolved
		}
		if dpkgBin, derr := resolveSystemBin("/usr/bin/dpkg", "/bin/dpkg"); derr == nil {
			if out, err := exec.Command(dpkgBin, "-S", "--", exe).CombinedOutput(); err == nil && bytes.Contains(out, []byte("kura")) { //nolint:gosec // fixed system dpkg with -- separator
				return domain.InstallModeDebPackage
			}
		}
	}
	return domain.InstallModeUserBinary
}

func (i *linuxAppInstaller) ApplyAndRestart(ctx context.Context, verifiedPackagePath string) error {
	if !filepath.IsAbs(verifiedPackagePath) {
		return fmt.Errorf("package path must be absolute")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	if i.Mode() == domain.InstallModeDebPackage || strings.HasSuffix(verifiedPackagePath, ".deb") {
		pkexecBin, err := resolveSystemBin("/usr/bin/pkexec", "/bin/pkexec")
		if err != nil {
			return err
		}
		aptGetBin, err := resolveSystemBin("/usr/bin/apt-get", "/bin/apt-get")
		if err != nil {
			return err
		}
		if err := exec.CommandContext(ctx, pkexecBin, aptGetBin, "install", "-y", "--", verifiedPackagePath).Run(); err != nil { //nolint:gosec // fixed system pkexec/apt-get on ML-DSA-87+SHA256 verified package
			return err
		}
	} else {
		if err := atomicReplaceExecutable(exe, verifiedPackagePath); err != nil {
			return err
		}
	}
	cmd := exec.Command(exe) //nolint:gosec // restarting verified self-executable
	return cmd.Start()
}

func atomicReplaceExecutable(targetExe, srcPath string) error {
	if resolved, err := filepath.EvalSymlinks(targetExe); err == nil {
		targetExe = resolved
	}
	dir := filepath.Dir(targetExe)
	tmp, err := os.CreateTemp(dir, ".kura-upgrade-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	in, err := os.Open(srcPath) //nolint:gosec // verified upgrade binary in 0700 staging dir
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
