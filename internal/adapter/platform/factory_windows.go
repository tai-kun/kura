//go:build windows

package platform

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/tai-kun/kura/internal/core/domain"
)

const (
	winCredTargetPrefix     = "app.kura.backup:"
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	credMaxBlobSize         = 512
)

var (
	advapi32DLL    = windows.NewLazySystemDLL("advapi32.dll")
	procCredReadW  = advapi32DLL.NewProc("CredReadW")
	procCredWriteW = advapi32DLL.NewProc("CredWriteW")
	procCredDelete = advapi32DLL.NewProc("CredDeleteW")
	procCredFree   = advapi32DLL.NewProc("CredFree")
)

type winCredential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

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

func systemExecutablePath(rel ...string) string {
	sysDir, err := windows.GetSystemDirectory()
	if err != nil || sysDir == "" {
		return rel[len(rel)-1]
	}
	parts := append([]string{sysDir}, rel...)
	return filepath.Join(parts...)
}

type winTaskScheduler struct{}

func (s *winTaskScheduler) Sync(ctx context.Context, jobs []domain.ScheduleJob) error {
	schtasks := systemExecutablePath("schtasks.exe")
	desired := make(map[string]struct{}, len(jobs))
	for _, job := range jobs {
		if len(job.Command) == 0 {
			return fmt.Errorf("empty command for scheduled job %q", job.ID)
		}
		for _, arg := range job.Command {
			if hasControlOrNewline(arg) {
				return fmt.Errorf("control character in scheduled command argument")
			}
		}
		taskName := `\Kura\` + sanitizeKey(job.ID)
		desired[strings.ToLower(taskName)] = struct{}{}
		taskXML, err := RenderWindowsTaskXML(job)
		if err != nil {
			return err
		}
		if err := registerWindowsTaskXML(ctx, schtasks, taskName, taskXML); err != nil {
			return err
		}
	}
	if out, err := exec.CommandContext(ctx, schtasks, "/Query", "/FO", "CSV", "/NH").Output(); err == nil {
		for _, existing := range parseSchtasksKuraNames(string(out)) {
			if _, ok := desired[strings.ToLower(existing)]; !ok {
				_ = exec.CommandContext(ctx, schtasks, "/Delete", "/F", "/TN", existing).Run()
			}
		}
	}
	return nil
}

func registerWindowsTaskXML(ctx context.Context, schtasks, taskName, xmlContent string) error {
	tmp, err := os.CreateTemp("", "kura-task-*.xml")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err := tmp.WriteString(xmlContent); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return exec.CommandContext(ctx, schtasks, "/Create", "/F", "/TN", taskName, "/XML", tmpPath).Run()
}

func (s *winTaskScheduler) Status(ctx context.Context, jobID string) (domain.ScheduleStatus, error) {
	taskName := `\Kura\` + sanitizeKey(jobID)
	err := exec.CommandContext(ctx, systemExecutablePath("schtasks.exe"), "/Query", "/TN", taskName).Run()
	return domain.ScheduleStatus{Enabled: err == nil}, nil
}

type winCredentialStore struct{}

func (s *winCredentialStore) Get(_ context.Context, key string) (string, error) {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return "", domain.NewCodedError(domain.ErrCodeSecretNotFound, map[string]any{"key": key})
	}
	targetName, err := windows.UTF16PtrFromString(winCredTargetPrefix + key)
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	var cred *winCredential
	r1, _, callErr := procCredReadW.Call(
		uintptr(unsafe.Pointer(targetName)),
		uintptr(credTypeGeneric),
		0,
		uintptr(unsafe.Pointer(&cred)),
	)
	if r1 == 0 || cred == nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, callErr, map[string]any{"key": key})
	}
	defer func() {
		_, _, _ = procCredFree.Call(uintptr(unsafe.Pointer(cred)))
	}()

	if cred.CredentialBlob == nil || cred.CredentialBlobSize == 0 {
		return "", nil
	}
	raw := unsafe.Slice(cred.CredentialBlob, cred.CredentialBlobSize)
	buf := make([]byte, len(raw))
	copy(buf, raw)
	defer clear(buf)
	return string(buf), nil
}

func (s *winCredentialStore) Set(_ context.Context, key, value string) error {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return domain.InvalidField("password_keyring_key", "invalid keyring key")
	}
	targetName, err := windows.UTF16PtrFromString(winCredTargetPrefix + key)
	if err != nil {
		return err
	}
	userName, err := windows.UTF16PtrFromString("kura")
	if err != nil {
		return err
	}
	blob := []byte(value)
	defer clear(blob)
	if len(blob) > credMaxBlobSize {
		return domain.InvalidField("password", "password exceeds Windows Credential Manager 512-byte limit")
	}

	cred := winCredential{
		Type:       credTypeGeneric,
		TargetName: targetName,
		UserName:   userName,
		Persist:    credPersistLocalMachine,
	}
	if len(blob) > 0 {
		cred.CredentialBlobSize = uint32(len(blob))
		cred.CredentialBlob = unsafe.SliceData(blob)
	}
	r1, _, callErr := procCredWriteW.Call(
		uintptr(unsafe.Pointer(&cred)),
		0,
	)
	runtime.KeepAlive(targetName)
	runtime.KeepAlive(userName)
	runtime.KeepAlive(blob)
	if r1 == 0 {
		return callErr
	}
	return nil
}

func (s *winCredentialStore) Delete(_ context.Context, key string) error {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return domain.InvalidField("password_keyring_key", "invalid keyring key")
	}
	targetName, err := windows.UTF16PtrFromString(winCredTargetPrefix + key)
	if err != nil {
		return err
	}
	r1, _, callErr := procCredDelete.Call(
		uintptr(unsafe.Pointer(targetName)),
		uintptr(credTypeGeneric),
		0,
	)
	if r1 == 0 {
		return callErr
	}
	return nil
}

type winMountChecker struct{}

func (m *winMountChecker) VerifyMounted(_ context.Context, mountPoint, markerFile string) error {
	cleanMP := filepath.Clean(mountPoint)
	info, err := os.Stat(cleanMP)
	if err != nil || !info.IsDir() {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	mpPtr, err := windows.UTF16PtrFromString(cleanMP)
	if err != nil {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	volBuf := make([]uint16, windows.MAX_LONG_PATH)
	if err := windows.GetVolumePathName(mpPtr, &volBuf[0], uint32(len(volBuf))); err != nil {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	volPath := filepath.Clean(windows.UTF16ToString(volBuf))
	if !strings.EqualFold(volPath, cleanMP) {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	driveType := windows.GetDriveType(&volBuf[0])
	if driveType == windows.DRIVE_UNKNOWN || driveType == windows.DRIVE_NO_ROOT_DIR {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": cleanMP})
	}
	return verifyMarkerFile(cleanMP, markerFile)
}

type winNotifier struct{}

func (n *winNotifier) Notify(ctx context.Context, _ domain.NotifyLevel, title, body string) error {
	const script = `[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null; Write-Output ($env:KURA_NOTIFY_TITLE + ': ' + $env:KURA_NOTIFY_BODY)`
	psPath := systemExecutablePath("WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, psPath, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(),
		"KURA_NOTIFY_TITLE="+title,
		"KURA_NOTIFY_BODY="+body,
	)
	return cmd.Run()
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
	defer func() { _ = windows.CloseHandle(h) }()
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259
}

type winAppInstaller struct{}

func (i *winAppInstaller) Mode() domain.InstallMode {
	exe, err := os.Executable()
	if err != nil {
		return domain.InstallModeWinPortable
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	lowerExe := strings.ToLower(filepath.Clean(exe))
	for _, envKey := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		pf := strings.TrimSpace(os.Getenv(envKey))
		if pf == "" {
			continue
		}
		prefix := strings.ToLower(filepath.Clean(pf)) + string(filepath.Separator)
		if strings.HasPrefix(lowerExe, prefix) {
			return domain.InstallModeWinInstaller
		}
	}
	return domain.InstallModeWinPortable
}

const (
	winCreateNewProcessGroup = 0x00000200
	winDetachedProcess       = 0x00000008
)

func (i *winAppInstaller) ApplyAndRestart(_ context.Context, verifiedPackagePath string) error {
	if !filepath.IsAbs(verifiedPackagePath) {
		return fmt.Errorf("package path must be absolute")
	}
	lowerBase := strings.ToLower(filepath.Base(verifiedPackagePath))
	if i.Mode() == domain.InstallModeWinInstaller && (strings.Contains(lowerBase, "setup") || strings.Contains(lowerBase, "installer") || strings.HasSuffix(lowerBase, ".msi")) {
		cmd := exec.Command(verifiedPackagePath, "/SILENT") //nolint:gosec // ML-DSA-87+SHA256 verified Windows installer
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winCreateNewProcessGroup | winDetachedProcess}
		return cmd.Start()
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	tmpPath, err := copyToSameVolume(filepath.Dir(exe), verifiedPackagePath)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpPath) }()

	oldPath := exe + ".old"
	_ = os.Remove(oldPath)
	if err := os.Rename(exe, oldPath); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, exe); err != nil {
		_ = os.Rename(oldPath, exe)
		return err
	}
	cmd := exec.Command(exe) //nolint:gosec // restarting verified self-executable
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winCreateNewProcessGroup | winDetachedProcess}
	return cmd.Start()
}

func copyToSameVolume(dstDir, srcPath string) (string, error) {
	in, err := os.Open(srcPath) //nolint:gosec // verified upgrade binary path
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()

	tmp, err := os.CreateTemp(dstDir, ".kura-upgrade-*.exe")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

func cleanupOldExecutable() {
	if exe, err := os.Executable(); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = resolved
		}
		_ = os.Remove(exe + ".old")
	}
}
