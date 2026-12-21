package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

var _ port.EnvChecker = (*DefaultEnvChecker)(nil)

// DefaultEnvChecker verifies restic, rclone PQ-TLS readiness, FUSE support, and scheduler availability.
type DefaultEnvChecker struct {
	rcloneConfigPath string
}

// NewDefaultEnvChecker creates a DefaultEnvChecker.
func NewDefaultEnvChecker(rcloneConfigPath string) *DefaultEnvChecker {
	return &DefaultEnvChecker{rcloneConfigPath: rcloneConfigPath}
}

// Check runs runtime environment diagnostics for CLI and GUI health views.
func (c *DefaultEnvChecker) Check(ctx context.Context, cfg domain.AppConfig, appVersion string) domain.EnvHealth {
	resticPath := cfg.Binaries.ResticPath
	if strings.TrimSpace(resticPath) == "" {
		resticPath = "restic"
	}
	rclonePath := cfg.Binaries.RclonePath
	if strings.TrimSpace(rclonePath) == "" {
		rclonePath = "rclone"
	}

	var (
		resticStatus domain.BinaryStatus
		rcloneBin    domain.BinaryStatus
		wg           sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		resticStatus = checkBinary(ctx, resticPath, "version")
	}()
	go func() {
		defer wg.Done()
		rcloneBin = checkBinary(ctx, rclonePath, "version")
	}()
	wg.Wait()

	rcloneVer, goVer, pqReady := ParseRcloneVersion(rcloneBin.Version, os.Getenv("GODEBUG"))
	if rcloneVer != "" {
		rcloneBin.Version = rcloneVer
	}
	rcloneStatus := domain.RcloneStatus{
		BinaryStatus: rcloneBin,
		GoVersion:    goVer,
		PQTLSReady:   pqReady,
		ConfigPath:   c.rcloneConfigPath,
	}

	fuseStatus := checkFuse()
	schedOK, schedNote := checkSchedulerTool()

	return domain.EnvHealth{
		Healthy:       resticStatus.Available && schedOK,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		AppVersion:    appVersion,
		Restic:        resticStatus,
		Rclone:        rcloneStatus,
		Fuse:          fuseStatus,
		SchedulerOK:   schedOK,
		SchedulerNote: schedNote,
		CheckedAt:     time.Now().UTC(),
	}
}

func checkBinary(ctx context.Context, bin, arg string) domain.BinaryStatus {
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return domain.BinaryStatus{
			Available: false,
			Path:      bin,
			Error:     err.Error(),
		}
	}
	cmd := exec.CommandContext(ctx, resolved, arg) //nolint:gosec // version probe for validated binary with sanitized env
	envMap := buildSanitizedParentEnvMap()
	envMap["LC_ALL"] = "C"
	envMap["LANG"] = "C"
	env := make([]string, 0, len(envMap))
	for k, v := range envMap {
		env = append(env, k+"="+v)
	}
	cmd.Env = env

	outBuf := newLimitedBuffer(maxStdoutBytes)
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf
	err = cmd.Run()
	out := outBuf.String()
	if err != nil {
		errMsg := strings.TrimSpace(out)
		if errMsg == "" {
			errMsg = err.Error()
		}
		return domain.BinaryStatus{
			Available: false,
			Path:      resolved,
			Error:     errMsg,
		}
	}
	firstLine := strings.TrimSpace(out)
	baseName := strings.TrimSuffix(strings.ToLower(filepath.Base(resolved)), ".exe")
	if nl := strings.IndexByte(firstLine, '\n'); nl > 0 && baseName == "restic" {
		firstLine = strings.TrimSpace(firstLine[:nl])
	}
	return domain.BinaryStatus{
		Available: true,
		Path:      resolved,
		Version:   firstLine,
	}
}

func checkFuse() domain.FuseStatus {
	switch runtime.GOOS {
	case "linux":
		if p, err := exec.LookPath("fusermount3"); err == nil {
			return domain.FuseStatus{Supported: true, Available: true, Binary: p}
		}
		if p, err := exec.LookPath("fusermount"); err == nil {
			return domain.FuseStatus{Supported: true, Available: true, Binary: p}
		}
		return domain.FuseStatus{Supported: true, Available: false}
	case "darwin":
		for _, candidate := range []string{"/Library/Filesystems/macfuse.fs", "/Library/Filesystems/fuse-t.fs"} {
			if _, err := os.Stat(candidate); err == nil {
				return domain.FuseStatus{Supported: true, Available: true, Binary: candidate}
			}
		}
		return domain.FuseStatus{Supported: true, Available: false}
	default:
		return domain.FuseStatus{Supported: false, Available: false}
	}
}

func checkSchedulerTool() (bool, string) {
	switch runtime.GOOS {
	case "linux":
		if _, err := exec.LookPath("systemctl"); err == nil {
			return true, "systemd --user"
		}
		return false, "systemctl not found"
	case "darwin":
		if _, err := exec.LookPath("launchctl"); err == nil {
			return true, "launchd"
		}
		return false, "launchctl not found"
	case "windows":
		if _, err := exec.LookPath("schtasks"); err == nil {
			return true, "Task Scheduler"
		}
		return false, "schtasks not found"
	default:
		return false, "unsupported OS"
	}
}
