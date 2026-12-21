//go:build linux

package platform

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
)

//declscope:shared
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
	cfgBase := os.Getenv("XDG_CONFIG_HOME")
	if cfgBase == "" {
		cfgBase = filepath.Join(home, ".config")
	}
	dataBase := os.Getenv("XDG_DATA_HOME")
	if dataBase == "" {
		dataBase = filepath.Join(home, ".local", "share")
	}
	return &Bundle{
		Paths: paths,
		Scheduler: &systemdScheduler{
			unitDir:       filepath.Join(cfgBase, "systemd", "user"),
			timerStampDir: filepath.Join(dataBase, "systemd", "timers"),
		},
		SecretStore:      newLinuxSecretStore(),
		MountChecker:     &linuxMountChecker{mountInfoPath: "/proc/self/mountinfo"},
		Notifier:         &dbusNotifier{},
		ProcessLocker:    &flockProcessLocker{lockDir: paths.LockDir()},
		LocaleDetector:   &envLocaleDetector{},
		ProcessInspector: &unixProcessInspector{},
		AppInstaller:     &linuxAppInstaller{},
	}, nil
}

type systemdScheduler struct {
	unitDir       string
	timerStampDir string
	nowFn         func() time.Time
	systemctlBin  string
}

type syncedTimerState struct {
	existed      bool
	changed      bool
	timerChanged bool
	persistent   bool
}

func (s *systemdScheduler) resolveTimerStampDir() string {
	if strings.TrimSpace(s.timerStampDir) != "" {
		return s.timerStampDir
	}
	dataBase := os.Getenv("XDG_DATA_HOME")
	if dataBase == "" {
		home, _ := os.UserHomeDir()
		dataBase = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataBase, "systemd", "timers")
}

func (s *systemdScheduler) resolveSystemctl() (string, error) {
	if strings.TrimSpace(s.systemctlBin) != "" {
		return s.systemctlBin, nil
	}
	return resolveSystemBin("/usr/bin/systemctl", "/bin/systemctl")
}

func (s *systemdScheduler) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *systemdScheduler) ensureTimerStamp(unitBase string) error {
	stampDir := s.resolveTimerStampDir()
	if err := os.MkdirAll(stampDir, 0o700); err != nil {
		return err
	}
	stampPath := filepath.Join(stampDir, "stamp-"+unitBase+".timer")
	f, err := os.OpenFile(stampPath, os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // app-managed systemd timer stamp in XDG data dir
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	now := s.now()
	return os.Chtimes(stampPath, now, now)
}

func (s *systemdScheduler) removeTimerStamp(unitBase string) {
	stampDir := s.resolveTimerStampDir()
	_ = os.Remove(filepath.Join(stampDir, "stamp-"+unitBase+".timer"))
}

func (s *systemdScheduler) Sync(ctx context.Context, jobs []domain.ScheduleJob) error {
	if err := os.MkdirAll(s.unitDir, 0o700); err != nil {
		return err
	}

	desired := make(map[string]syncedTimerState, len(jobs))
	anyUnitModified := false
	for _, job := range jobs {
		unitBase := "kura-" + sanitizeKey(job.ID)

		serviceContent, err := renderSystemdService(job)
		if err != nil {
			return err
		}
		timerContent, err := renderSystemdTimer(job)
		if err != nil {
			return err
		}

		servicePath := filepath.Join(s.unitDir, unitBase+".service")
		timerPath := filepath.Join(s.unitDir, unitBase+".timer")
		oldService, svcErr := os.ReadFile(servicePath) //nolint:gosec // app-managed systemd unit in user unitDir
		oldTimer, tmrErr := os.ReadFile(timerPath)     //nolint:gosec // app-managed systemd unit in user unitDir
		existed := tmrErr == nil
		serviceChanged := svcErr != nil || !bytes.Equal(oldService, []byte(serviceContent))
		timerChanged := tmrErr != nil || !bytes.Equal(oldTimer, []byte(timerContent))
		changed := serviceChanged || timerChanged

		if serviceChanged {
			if err := writeFileAtomic(servicePath, []byte(serviceContent), 0o600); err != nil {
				return err
			}
		}
		if timerChanged {
			if err := writeFileAtomic(timerPath, []byte(timerContent), 0o600); err != nil {
				return err
			}
		}
		if changed {
			anyUnitModified = true
		}
		desired[unitBase] = syncedTimerState{
			existed:      existed,
			changed:      changed,
			timerChanged: timerChanged,
			persistent:   job.Persistent,
		}
	}

	systemctlBin, systemctlErr := s.resolveSystemctl()

	entries, _ := os.ReadDir(s.unitDir)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "kura-") {
			continue
		}
		var base string
		switch {
		case strings.HasSuffix(name, ".service"):
			base = strings.TrimSuffix(name, ".service")
		case strings.HasSuffix(name, ".timer"):
			base = strings.TrimSuffix(name, ".timer")
		default:
			continue
		}
		if _, ok := desired[base]; !ok {
			if strings.HasSuffix(name, ".timer") {
				if systemctlErr == nil {
					_ = exec.CommandContext(ctx, systemctlBin, "--user", "disable", "--now", "--", name).Run() //nolint:gosec // fixed system systemctl with -- separator
				}
				s.removeTimerStamp(base)
			}
			_ = os.Remove(filepath.Join(s.unitDir, name))
			anyUnitModified = true
		}
	}

	if systemctlErr != nil {
		for base, st := range desired {
			if !st.existed && st.persistent {
				_ = s.ensureTimerStamp(base)
			}
		}
		return nil
	}

	if anyUnitModified {
		out, err := exec.CommandContext(ctx, systemctlBin, "--user", "daemon-reload").CombinedOutput() //nolint:gosec // fixed system systemctl
		if err != nil {
			if isSystemdSessionUnavailable(string(out)) {
				for base, st := range desired {
					if !st.existed && st.persistent {
						_ = s.ensureTimerStamp(base)
					}
				}
				return nil
			}
			return fmt.Errorf("systemctl daemon-reload: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	for base, st := range desired {
		unit := base + ".timer"
		out, enabledErr := exec.CommandContext(ctx, systemctlBin, "--user", "is-enabled", "--", unit).Output() //nolint:gosec // fixed system systemctl with sanitized unit name
		state := strings.TrimSpace(string(out))
		isAlreadyEnabled := enabledErr == nil && (state == "enabled" || state == "enabled-runtime")
		isExplicitlyDisabled := isSystemdDisabledState(state)
		switch {
		case !st.existed || isExplicitlyDisabled:
			// Pre-seed the systemd persistent timer stamp at current time so Persistent=true does not fire immediately on first enable.
			if st.persistent {
				_ = s.ensureTimerStamp(base)
			}
			if cmdOut, err := exec.CommandContext(ctx, systemctlBin, "--user", "enable", "--now", "--", unit).CombinedOutput(); err != nil { //nolint:gosec // fixed system systemctl with sanitized unit name
				return fmt.Errorf("systemctl enable %s: %w (%s)", unit, err, strings.TrimSpace(string(cmdOut)))
			}
		case isAlreadyEnabled && st.changed:
			// Refresh the persistent timer stamp before restarting a modified .timer unit so systemd does not fire immediately for past calendar times.
			if st.timerChanged && st.persistent {
				_ = s.ensureTimerStamp(base)
			}
			if cmdOut, err := exec.CommandContext(ctx, systemctlBin, "--user", "restart", "--", unit).CombinedOutput(); err != nil { //nolint:gosec // fixed system systemctl with sanitized unit name
				return fmt.Errorf("systemctl restart %s: %w (%s)", unit, err, strings.TrimSpace(string(cmdOut)))
			}
		case !isAlreadyEnabled && st.changed:
			if cmdOut, err := exec.CommandContext(ctx, systemctlBin, "--user", "enable", "--now", "--", unit).CombinedOutput(); err != nil { //nolint:gosec // fixed system systemctl with sanitized unit name
				return fmt.Errorf("systemctl enable %s: %w (%s)", unit, err, strings.TrimSpace(string(cmdOut)))
			}
		}
	}
	return nil
}

func isSystemdSessionUnavailable(output string) bool {
	lower := strings.ToLower(output)
	return strings.Contains(lower, "failed to connect to bus") ||
		strings.Contains(lower, "failed to connect to user scope bus") ||
		strings.Contains(lower, "no medium found") ||
		strings.Contains(lower, "system has not been booted with systemd") ||
		strings.Contains(lower, "transport endpoint is not connected")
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

func isSystemdDisabledState(state string) bool {
	switch state {
	case "disabled", "static", "not-found", "masked", "indirect", "generated":
		return true
	default:
		return false
	}
}

func renderSystemdTimer(job domain.ScheduleJob) (string, error) {
	descID, err := escapeSystemdValue(job.ID)
	if err != nil {
		return "", err
	}
	if hasControlOrNewline(job.OnCalendar) || strings.ContainsAny(job.OnCalendar, "[]") {
		return "", fmt.Errorf("invalid OnCalendar value")
	}
	onCalendar := job.OnCalendar
	if sched, ok := domain.ParseStructuredSchedule(job.OnCalendar); ok {
		onCalendar = sched.SystemdOnCalendar()
	}
	persistent := "true"
	if !job.Persistent {
		persistent = "false"
	}
	return fmt.Sprintf("[Unit]\nDescription=Kura Schedule Timer (%s)\n\n[Timer]\nOnCalendar=%s\nPersistent=%s\n\n[Install]\nWantedBy=timers.target\n",
		descID, onCalendar, persistent), nil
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
		// Linux /proc/self/mountinfo field 5 (index 4) encodes spaces/tabs/newlines/backslashes as octal escapes.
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

type linuxAppInstaller struct{}

func (i *linuxAppInstaller) Mode() domain.InstallMode {
	exe, err := resolveCurrentExecutable()
	if err == nil {
		if dpkgBin, derr := resolveSystemBin("/usr/bin/dpkg", "/bin/dpkg"); derr == nil {
			if out, err := exec.Command(dpkgBin, "-S", "--", exe).CombinedOutput(); err == nil && isKuraDebOwner(out) { //nolint:gosec // fixed system dpkg with -- separator
				return domain.InstallModeDebPackage
			}
		}
	}
	return domain.InstallModeUserBinary
}

func isKuraDebOwner(out []byte) bool {
	for _, line := range strings.Split(string(out), "\n") {
		pkg, _, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		if strings.TrimSpace(pkg) == "kura" {
			return true
		}
	}
	return false
}

func (i *linuxAppInstaller) ApplyAndRestart(ctx context.Context, verifiedPackagePath string) error {
	if !filepath.IsAbs(verifiedPackagePath) {
		return fmt.Errorf("package path must be absolute")
	}
	exe, err := resolveCurrentExecutable()
	if err != nil {
		return err
	}
	if strings.HasSuffix(strings.ToLower(verifiedPackagePath), ".deb") {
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
	return startDetachedExecutable(exe)
}
