package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

var _ port.SnapshotEngine = (*ResticEngine)(nil)

const (
	maxDetailLogBytes = 256 * 1024
	maxStdoutBytes    = 64 * 1024 * 1024
)

var (
	snapshotIDRe = regexp.MustCompile(`^(latest|[0-9a-fA-F]{8,64})$`)
	lockIDRe     = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

// ResticEngine implements port.SnapshotEngine by invoking the restic CLI.
type ResticEngine struct {
	binaryPath string
	rclonePath string
	runtimeDir string
}

// NewResticEngine creates a ResticEngine using the given binary path (defaults to "restic").
func NewResticEngine(binaryPath string) *ResticEngine {
	if strings.TrimSpace(binaryPath) == "" {
		binaryPath = "restic"
	}
	return &ResticEngine{binaryPath: binaryPath}
}

// SetRclonePath configures the explicit rclone binary path forwarded via -o rclone.program.
func (e *ResticEngine) SetRclonePath(rclonePath string) {
	e.rclonePath = strings.TrimSpace(rclonePath)
}

// SetRuntimeDir configures the user-private runtime directory for temporary file lists.
func (e *ResticEngine) SetRuntimeDir(dir string) {
	e.runtimeDir = strings.TrimSpace(dir)
}

// Init initializes a new restic repository.
func (e *ResticEngine) Init(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error {
	args, err := e.commandArgs(spec, passwordCmd, "init", "--json")
	if err != nil {
		return err
	}
	_, _, err = e.run(ctx, spec, args)
	return err
}

// Backup runs restic backup with NUL-delimited file list input and streams NDJSON progress.
func (e *ResticEngine) Backup(
	ctx context.Context,
	spec port.RepoSpec,
	req domain.BackupRequest,
	onProgress func(domain.Progress),
) (domain.BackupResult, error) {
	// Use a 0600 temp file with --files-from-raw (NUL-delimited) to prevent newline injection and ARG_MAX limits.
	filesPath, cleanup, err := writeFilesList(e.runtimeDir, req.Files)
	if err != nil {
		return domain.BackupResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}
	defer cleanup()

	subArgs := []string{"backup", "--json", "--files-from-raw=" + filesPath}
	for _, tag := range req.Tags {
		if tag != "" {
			subArgs = append(subArgs, "--tag="+tag)
		}
	}
	if req.UploadLimitKiB > 0 {
		subArgs = append(subArgs, "--limit-upload="+strconv.Itoa(req.UploadLimitKiB))
	}
	if req.DryRun {
		subArgs = append(subArgs, "--dry-run")
	}
	args, err := e.commandArgs(spec, req.PasswordCmd, subArgs...)
	if err != nil {
		return domain.BackupResult{}, err
	}

	cmd := exec.CommandContext(ctx, e.binaryPath, args...) //nolint:gosec // validated restic binary with -- separators and sanitized env
	cmd.Env = buildResticEnv(spec)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return domain.BackupResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}
	stderrBuf := newLimitedBuffer(maxDetailLogBytes)
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		return domain.BackupResult{}, classifyResticError(ctx.Err(), -1, stderrBuf.String(), err)
	}

	var (
		res       domain.BackupResult
		detailLog strings.Builder
	)

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		ev, parseErr := parseBackupNDJSONLine(line)
		if parseErr != nil {
			continue
		}
		switch ev.kind {
		case backupEventStatus:
			if onProgress != nil {
				onProgress(ev.progress)
			}
		case backupEventSummary:
			res.SnapshotID = ev.summary.SnapshotID
			res.FilesNew = ev.summary.FilesNew
			res.FilesChanged = ev.summary.FilesChanged
			res.FilesUnmodified = ev.summary.FilesUnmodified
			res.BytesAdded = ev.summary.BytesAdded
			res.BytesProcessed = ev.summary.BytesProcessed
		case backupEventError:
			res.SkippedCount++
			if detailLog.Len() < maxDetailLogBytes {
				detailLog.WriteString(ev.errorMsg)
				detailLog.WriteByte('\n')
			}
		}
	}
	scanErr := sc.Err()
	waitErr := cmd.Wait()

	if stderrBuf.Len() > 0 && detailLog.Len() < maxDetailLogBytes {
		if detailLog.Len() > 0 {
			detailLog.WriteByte('\n')
		}
		rem := maxDetailLogBytes - detailLog.Len()
		s := strings.TrimSpace(stderrBuf.String())
		if len(s) > rem {
			s = s[:rem]
		}
		detailLog.WriteString(s)
	}
	res.DetailLog = strings.TrimSpace(detailLog.String())

	if waitErr != nil {
		exitCode := extractExitCode(waitErr)
		// Restic exits with code 3 when some source files could not be read but a snapshot was still created.
		if exitCode == 3 && res.SnapshotID != "" {
			return res, nil
		}
		return res, classifyResticError(ctx.Err(), exitCode, stderrBuf.String(), waitErr)
	}
	if scanErr != nil {
		return res, domain.WrapCodedError(domain.ErrCodeEngineFailed, scanErr, map[string]any{"detail": scanErr.Error()})
	}
	return res, nil
}

// Snapshots lists snapshots in the repository, optionally filtered by tags.
func (e *ResticEngine) Snapshots(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
	tags []string,
) ([]domain.SnapshotInfo, error) {
	subArgs := []string{"snapshots", "--json"}
	for _, tag := range tags {
		if tag != "" {
			subArgs = append(subArgs, "--tag="+tag)
		}
	}
	args, err := e.commandArgs(spec, passwordCmd, subArgs...)
	if err != nil {
		return nil, err
	}

	stdout, _, err := e.run(ctx, spec, args)
	if err != nil {
		return nil, err
	}
	return parseSnapshotsJSON(stdout)
}

// Forget applies retention policy and enforces min_keep_guard before destructive removal.
func (e *ResticEngine) Forget(
	ctx context.Context,
	spec port.RepoSpec,
	req domain.ForgetRequest,
) (domain.ForgetResult, error) {
	if req.Retention.GroupBy != "" && !isValidGroupBy(req.Retention.GroupBy) {
		return domain.ForgetResult{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field": "retention.group_by",
		})
	}
	buildForgetArgs := func(dryRun bool) ([]string, error) {
		subArgs := []string{"forget", "--json"}
		if req.Retention.GroupBy != "" {
			subArgs = append(subArgs, "--group-by="+req.Retention.GroupBy)
		}
		if req.Retention.KeepLast > 0 {
			subArgs = append(subArgs, "--keep-last="+strconv.Itoa(req.Retention.KeepLast))
		}
		if req.Retention.KeepDaily > 0 {
			subArgs = append(subArgs, "--keep-daily="+strconv.Itoa(req.Retention.KeepDaily))
		}
		if req.Retention.KeepWeekly > 0 {
			subArgs = append(subArgs, "--keep-weekly="+strconv.Itoa(req.Retention.KeepWeekly))
		}
		if req.Retention.KeepMonthly > 0 {
			subArgs = append(subArgs, "--keep-monthly="+strconv.Itoa(req.Retention.KeepMonthly))
		}
		for _, tag := range req.Tags {
			if tag != "" {
				subArgs = append(subArgs, "--tag="+tag)
			}
		}
		if dryRun {
			subArgs = append(subArgs, "--dry-run")
		}
		return e.commandArgs(spec, req.PasswordCmd, subArgs...)
	}

	// Pre-flight dry-run enforces min_keep_guard so a misconfigured policy cannot wipe all snapshots.
	if req.Retention.MinKeepGuard >= 1 {
		dryArgs, err := buildForgetArgs(true)
		if err != nil {
			return domain.ForgetResult{}, err
		}
		dryOut, _, err := e.run(ctx, spec, dryArgs)
		if err != nil {
			return domain.ForgetResult{}, err
		}
		preview, err := parseForgetJSON(dryOut)
		if err != nil {
			return domain.ForgetResult{}, err
		}
		if len(preview.RemovedSnapshots) > 0 && len(preview.KeptSnapshots) < req.Retention.MinKeepGuard {
			preview.GuardTriggered = true
			return preview, nil
		}
		if req.DryRun {
			return preview, nil
		}
	}

	args, err := buildForgetArgs(req.DryRun)
	if err != nil {
		return domain.ForgetResult{}, err
	}
	stdout, _, err := e.run(ctx, spec, args)
	if err != nil {
		return domain.ForgetResult{}, err
	}
	return parseForgetJSON(stdout)
}

// Prune removes unreferenced pack data from the repository.
func (e *ResticEngine) Prune(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error {
	args, err := e.commandArgs(spec, passwordCmd, "prune")
	if err != nil {
		return err
	}
	_, _, err = e.run(ctx, spec, args)
	return err
}

// Check verifies repository integrity and optionally reads a data subset.
func (e *ResticEngine) Check(
	ctx context.Context,
	spec port.RepoSpec,
	req domain.CheckRequest,
) (domain.CheckResult, error) {
	subArgs := []string{"check"}
	if req.ReadDataSubset != "" {
		subset, err := domain.ParseReadDataSubset(req.ReadDataSubset)
		if err != nil {
			return domain.CheckResult{}, err
		}
		subArgs = append(subArgs, "--read-data-subset="+subset.String())
	}
	args, err := e.commandArgs(spec, req.PasswordCmd, subArgs...)
	if err != nil {
		return domain.CheckResult{}, err
	}

	stdout, stderr, runErr := e.run(ctx, spec, args)
	detail := strings.TrimSpace(strings.Join([]string{strings.TrimSpace(string(stdout)), strings.TrimSpace(stderr)}, "\n"))
	if len(detail) > maxDetailLogBytes {
		detail = detail[:maxDetailLogBytes]
	}
	res := domain.CheckResult{
		Passed:    runErr == nil,
		Subset:    req.ReadDataSubset,
		DetailLog: detail,
	}
	if runErr != nil {
		return res, runErr
	}
	return res, nil
}

// ListLocks returns all lock objects currently present in the repository without acquiring a lock.
func (e *ResticEngine) ListLocks(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
) ([]domain.LockInfo, error) {
	listArgs, err := e.commandArgs(spec, passwordCmd, "list", "locks", "--no-lock", "-q")
	if err != nil {
		return nil, err
	}
	stdout, _, err := e.run(ctx, spec, listArgs)
	if err != nil {
		return nil, err
	}

	var locks []domain.LockInfo
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	for sc.Scan() {
		id := strings.TrimSpace(sc.Text())
		if id == "" {
			continue
		}
		if !lockIDRe.MatchString(id) {
			return nil, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{
				"detail": "invalid lock identifier returned by repository",
			})
		}
		catArgs, err := e.commandArgs(spec, passwordCmd, "cat", "lock", "--no-lock", "--json", "--", id)
		if err != nil {
			return nil, err
		}
		lockOut, _, err := e.run(ctx, spec, catArgs)
		if err != nil {
			return nil, err
		}
		var raw struct {
			Time      time.Time `json:"time"`
			Exclusive bool      `json:"exclusive"`
			Hostname  string    `json:"hostname"`
			PID       int       `json:"pid"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(lockOut), &raw); err != nil {
			return nil, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{
				"detail": fmt.Sprintf("parse lock %s: %v", id, err),
			})
		}
		locks = append(locks, domain.LockInfo{
			ID:        id,
			Hostname:  raw.Hostname,
			PID:       raw.PID,
			CreatedAt: raw.Time,
			Exclusive: raw.Exclusive,
		})
	}
	if err := sc.Err(); err != nil {
		return nil, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}
	return locks, nil
}

// Unlock removes stale locks from the repository without using --remove-all.
func (e *ResticEngine) Unlock(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error {
	// Never pass --remove-all so active locks held by other processes are preserved.
	args, err := e.commandArgs(spec, passwordCmd, "unlock")
	if err != nil {
		return err
	}
	_, _, err = e.run(ctx, spec, args)
	return err
}

// ListFiles lists all files and directories contained in a snapshot.
func (e *ResticEngine) ListFiles(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
	snapshotID string,
) ([]domain.FileEntry, error) {
	if !snapshotIDRe.MatchString(snapshotID) {
		return nil, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "snapshot_id"})
	}
	args, err := e.commandArgs(spec, passwordCmd, "ls", "--json", "--", snapshotID)
	if err != nil {
		return nil, err
	}
	stdout, _, err := e.run(ctx, spec, args)
	if err != nil {
		return nil, err
	}

	var entries []domain.FileEntry
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var raw struct {
			StructType  string    `json:"struct_type"`
			MessageType string    `json:"message_type"`
			Name        string    `json:"name"`
			Type        string    `json:"type"`
			Path        string    `json:"path"`
			Size        int64     `json:"size"`
			MTime       time.Time `json:"mtime"`
			Mode        uint32    `json:"mode"`
		}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		if raw.StructType != "node" && raw.MessageType != "node" {
			continue
		}
		entries = append(entries, domain.FileEntry{
			Name:  raw.Name,
			Type:  raw.Type,
			Path:  raw.Path,
			Size:  raw.Size,
			MTime: raw.MTime,
			Mode:  raw.Mode,
		})
	}
	if err := sc.Err(); err != nil {
		return nil, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}
	return entries, nil
}

// Diff compares two snapshots, falling back to plain-text parsing on older restic versions without --json.
func (e *ResticEngine) Diff(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
	fromID, toID string,
) ([]domain.DiffEntry, error) {
	if !snapshotIDRe.MatchString(fromID) {
		return nil, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "from_snapshot_id"})
	}
	if !snapshotIDRe.MatchString(toID) {
		return nil, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "to_snapshot_id"})
	}
	jsonArgs, err := e.commandArgs(spec, passwordCmd, "diff", "--json", "--", fromID, toID)
	if err != nil {
		return nil, err
	}
	stdout, stderr, runErr := e.run(ctx, spec, jsonArgs)
	if runErr == nil {
		entries, parseErr := parseDiffJSON(stdout)
		if parseErr == nil && len(entries) > 0 {
			return entries, nil
		}
		if parseErr == nil && !bytes.Contains(stdout, []byte(`"message_type"`)) && len(bytes.TrimSpace(stdout)) > 0 {
			return parseDiffText(string(stdout)), nil
		}
		return entries, parseErr
	}

	if !isUnknownFlagError(stderr) {
		return nil, runErr
	}

	textArgs, err := e.commandArgs(spec, passwordCmd, "diff", "--", fromID, toID)
	if err != nil {
		return nil, err
	}
	stdout, _, err = e.run(ctx, spec, textArgs)
	if err != nil {
		return nil, err
	}
	return parseDiffText(string(stdout)), nil
}

// Restore extracts a snapshot (or selected paths) into req.TargetDir.
func (e *ResticEngine) Restore(
	ctx context.Context,
	spec port.RepoSpec,
	req domain.RestoreRequest,
	_ func(domain.Progress),
) error {
	if !snapshotIDRe.MatchString(req.SnapshotID) {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "snapshot_id"})
	}
	if !req.Overwrite {
		if entries, err := os.ReadDir(req.TargetDir); err == nil && len(entries) > 0 {
			return domain.NewCodedError(domain.ErrCodeIO, map[string]any{
				"detail": "non-destructive restore target directory must be empty",
			})
		}
	}
	subArgs := []string{"restore", "--target=" + req.TargetDir}
	for _, inc := range req.Include {
		if inc != "" {
			subArgs = append(subArgs, "--include="+inc)
		}
	}
	subArgs = append(subArgs, "--", req.SnapshotID)
	args, err := e.commandArgs(spec, req.PasswordCmd, subArgs...)
	if err != nil {
		return err
	}
	_, _, err = e.run(ctx, spec, args)
	return err
}

// Mount mounts the repository via FUSE in the background and returns an idempotent unmount function.
func (e *ResticEngine) Mount(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
	mountDir string,
) (func() error, error) {
	if runtime.GOOS == "windows" {
		return nil, domain.NewCodedError(domain.ErrCodeMountNotSupported, nil)
	}
	if err := os.MkdirAll(mountDir, 0o700); err != nil {
		return nil, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}

	preDev, hasPreDev := pathDeviceID(mountDir)

	args, err := e.commandArgs(spec, passwordCmd, "mount", "--", mountDir)
	if err != nil {
		return nil, err
	}

	cmd := exec.Command(e.binaryPath, args...) //nolint:gosec // validated restic binary with -- separator and sanitized env
	cmd.Env = buildResticEnv(spec)
	stderrBuf := newLimitedBuffer(maxDetailLogBytes)
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		return nil, classifyResticError(ctx.Err(), -1, stderrBuf.String(), err)
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	readyDeadline := time.NewTimer(8 * time.Second)
	defer readyDeadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	mounted := false
	for !mounted {
		select {
		case <-ctx.Done():
			_ = stopMountProcess(cmd, mountDir, doneCh)
			return nil, classifyResticError(ctx.Err(), -1, stderrBuf.String(), ctx.Err())
		case waitErr := <-doneCh:
			return nil, classifyResticError(ctx.Err(), extractExitCode(waitErr), stderrBuf.String(), waitErr)
		case <-readyDeadline.C:
			_ = stopMountProcess(cmd, mountDir, doneCh)
			return nil, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{
				"detail": "timed out waiting for FUSE mount readiness",
			})
		case <-ticker.C:
			if isMountReady(mountDir, preDev, hasPreDev) {
				mounted = true
			}
		}
	}

	var once sync.Once
	var unmountErr error
	return func() error {
		once.Do(func() {
			unmountErr = stopMountProcess(cmd, mountDir, doneCh)
		})
		return unmountErr
	}, nil
}

func (e *ResticEngine) commandArgs(spec port.RepoSpec, passwordCmd []string, subArgs ...string) ([]string, error) {
	hasDirectPassword := spec.Env != nil && spec.Env["RESTIC_PASSWORD"] != ""
	if len(passwordCmd) == 0 && !hasDirectPassword {
		return nil, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": "password command is required"})
	}
	args := make([]string, 0, 4+len(subArgs))
	if len(passwordCmd) > 0 {
		args = append(args, "--password-command="+shellQuoteJoin(passwordCmd))
	}
	if strings.HasPrefix(spec.URI, "rclone:") && e.rclonePath != "" {
		args = append(args, "-o", "rclone.program="+e.rclonePath)
	}
	args = append(args, subArgs...)
	return args, nil
}

func (e *ResticEngine) run(ctx context.Context, spec port.RepoSpec, args []string) ([]byte, string, error) {
	cmd := exec.CommandContext(ctx, e.binaryPath, args...) //nolint:gosec // validated restic binary with -- separators and sanitized env
	cmd.Env = buildResticEnv(spec)

	stdoutBuf := newLimitedBuffer(maxStdoutBytes)
	stderrBuf := newLimitedBuffer(maxDetailLogBytes)
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	err := cmd.Run()
	if err != nil {
		return stdoutBuf.Bytes(), stderrBuf.String(), classifyResticError(
			ctx.Err(),
			extractExitCode(err),
			stderrBuf.String(),
			err,
		)
	}
	return stdoutBuf.Bytes(), stderrBuf.String(), nil
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	total := len(p)
	if l.buf.Len() < l.limit {
		rem := l.limit - l.buf.Len()
		if len(p) > rem {
			p = p[:rem]
		}
		_, _ = l.buf.Write(p)
	}
	return total, nil
}

func (l *limitedBuffer) Bytes() []byte  { return l.buf.Bytes() }
func (l *limitedBuffer) String() string { return l.buf.String() }
func (l *limitedBuffer) Len() int       { return l.buf.Len() }

func isValidGroupBy(groupBy string) bool {
	parts := strings.Split(groupBy, ",")
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		switch strings.TrimSpace(p) {
		case "host", "paths", "tags", "none":
		default:
			return false
		}
	}
	return true
}

var allowedParentEnvKeys = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LOGNAME": true,
	"TMPDIR": true, "TEMP": true, "TMP": true,
	"XDG_CACHE_HOME": true, "XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_RUNTIME_DIR": true,
	"SYSTEMROOT": true, "APPDATA": true, "LOCALAPPDATA": true, "USERPROFILE": true,
	"GODEBUG": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
}

//declscope:shared // shared sanitized parent environment builder across engine tools
func buildSanitizedParentEnvMap() map[string]string {
	envMap := make(map[string]string)
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			if allowedParentEnvKeys[strings.ToUpper(k)] || allowedParentEnvKeys[k] {
				envMap[k] = v
			}
		}
	}
	return envMap
}

func buildResticEnv(spec port.RepoSpec) []string {
	// Minimize blast radius by forwarding only essential OS runtime env vars plus explicit spec.Env.
	envMap := buildSanitizedParentEnvMap()
	for k, v := range spec.Env {
		envMap[k] = v
	}
	envMap["LC_ALL"] = "C"
	envMap["LANG"] = "C"
	envMap["RESTIC_PROGRESS_FPS"] = "2"
	envMap["RESTIC_REPOSITORY"] = spec.URI

	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}

func shellQuoteJoin(parts []string) string {
	return shellQuoteJoinForOS(parts, runtime.GOOS)
}

func shellQuoteJoinForOS(parts []string, goos string) string {
	quoted := make([]string, len(parts))
	for i, p := range parts {
		if isShellSafeToken(p) {
			quoted[i] = p
			continue
		}
		if goos == "windows" {
			quoted[i] = escapeWindowsCommandArg(p)
			continue
		}
		quoted[i] = "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

func escapeWindowsCommandArg(s string) string {
	if s == "" {
		return `""`
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			backslashes++
		case '"':
			for j := 0; j < backslashes*2+1; j++ {
				b.WriteByte('\\')
			}
			b.WriteByte('"')
			backslashes = 0
		default:
			for j := 0; j < backslashes; j++ {
				b.WriteByte('\\')
			}
			backslashes = 0
			b.WriteByte(s[i])
		}
	}
	for j := 0; j < backslashes*2; j++ {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

func isShellSafeToken(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		isSafePunct := r == '_' || r == '-' || r == '.' || r == '/' || r == ':' || r == '=' || r == '+'
		if !isAlphaNum && !isSafePunct {
			return false
		}
	}
	return true
}

func writeFilesList(runtimeDir string, files []string) (string, func(), error) {
	tmpDir := ""
	if strings.TrimSpace(runtimeDir) != "" {
		if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
			return "", nil, err
		}
		tmpDir = runtimeDir
	}
	f, err := os.CreateTemp(tmpDir, "kura-files-*.raw")
	if err != nil {
		return "", nil, err
	}
	path := f.Name()
	cleanup := func() { _ = os.Remove(path) }

	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, err
	}
	w := bufio.NewWriter(f)
	for _, p := range files {
		if strings.IndexByte(p, 0) >= 0 {
			_ = f.Close()
			cleanup()
			return "", nil, fmt.Errorf("file path contains NUL byte")
		}
		if _, err := w.WriteString(p); err != nil {
			_ = f.Close()
			cleanup()
			return "", nil, err
		}
		if err := w.WriteByte(0); err != nil {
			_ = f.Close()
			cleanup()
			return "", nil, err
		}
	}
	if err := w.Flush(); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}

type backupEventKind int

const (
	backupEventUnknown backupEventKind = iota
	backupEventStatus
	backupEventSummary
	backupEventError
)

type backupEvent struct {
	kind     backupEventKind
	progress domain.Progress
	summary  domain.BackupResult
	errorMsg string
}

func parseBackupNDJSONLine(line string) (backupEvent, error) {
	var raw struct {
		MessageType         string   `json:"message_type"`
		PercentDone         float64  `json:"percent_done"`
		TotalBytes          int64    `json:"total_bytes"`
		BytesDone           int64    `json:"bytes_done"`
		SecondsElapsed      int64    `json:"seconds_elapsed"`
		CurrentFiles        []string `json:"current_files"`
		SnapshotID          string   `json:"snapshot_id"`
		FilesNew            int64    `json:"files_new"`
		FilesChanged        int64    `json:"files_changed"`
		FilesUnmodified     int64    `json:"files_unmodified"`
		DataAdded           int64    `json:"data_added"`
		TotalBytesProcessed int64    `json:"total_bytes_processed"`
		Item                string   `json:"item"`
		Error               struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return backupEvent{}, err
	}

	switch raw.MessageType {
	case "status":
		var current string
		if len(raw.CurrentFiles) > 0 {
			current = raw.CurrentFiles[0]
		}
		var speed int64
		if raw.SecondsElapsed > 0 {
			speed = raw.BytesDone / raw.SecondsElapsed
		}
		return backupEvent{
			kind: backupEventStatus,
			progress: domain.Progress{
				Percent:     raw.PercentDone * 100,
				BytesDone:   raw.BytesDone,
				BytesTotal:  raw.TotalBytes,
				CurrentFile: current,
				SpeedBps:    speed,
			},
		}, nil
	case "summary":
		return backupEvent{
			kind: backupEventSummary,
			summary: domain.BackupResult{
				SnapshotID:      raw.SnapshotID,
				FilesNew:        raw.FilesNew,
				FilesChanged:    raw.FilesChanged,
				FilesUnmodified: raw.FilesUnmodified,
				BytesAdded:      raw.DataAdded,
				BytesProcessed:  raw.TotalBytesProcessed,
			},
		}, nil
	case "error":
		msg := raw.Error.Message
		if raw.Item != "" {
			msg = fmt.Sprintf("%s: %s", raw.Item, msg)
		}
		return backupEvent{
			kind:     backupEventError,
			errorMsg: msg,
		}, nil
	default:
		return backupEvent{kind: backupEventUnknown}, nil
	}
}

type rawSnapshot struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Username string    `json:"username"`
	Paths    []string  `json:"paths"`
	Tags     []string  `json:"tags"`
	Summary  *struct {
		TotalBytesProcessed int64 `json:"total_bytes_processed"`
	} `json:"summary"`
}

func (r rawSnapshot) toDomain() domain.SnapshotInfo {
	var size int64
	if r.Summary != nil {
		size = r.Summary.TotalBytesProcessed
	}
	shortID := r.ShortID
	if shortID == "" && len(r.ID) >= 8 {
		shortID = r.ID[:8]
	}
	return domain.SnapshotInfo{
		ID:       r.ID,
		ShortID:  shortID,
		Time:     r.Time,
		Hostname: r.Hostname,
		Username: r.Username,
		Paths:    r.Paths,
		Tags:     r.Tags,
		Size:     size,
	}
}

func parseSnapshotsJSON(data []byte) ([]domain.SnapshotInfo, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var raw []rawSnapshot
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}
	out := make([]domain.SnapshotInfo, 0, len(raw))
	for _, item := range raw {
		out = append(out, item.toDomain())
	}
	return out, nil
}

func parseForgetJSON(data []byte) (domain.ForgetResult, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return domain.ForgetResult{}, nil
	}
	var groups []struct {
		Keep   []rawSnapshot `json:"keep"`
		Remove []rawSnapshot `json:"remove"`
	}
	if err := json.Unmarshal(trimmed, &groups); err != nil {
		return domain.ForgetResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}

	var res domain.ForgetResult
	for _, g := range groups {
		for _, s := range g.Keep {
			res.KeptSnapshots = append(res.KeptSnapshots, s.toDomain())
		}
		for _, s := range g.Remove {
			res.RemovedSnapshots = append(res.RemovedSnapshots, s.toDomain())
		}
	}
	return res, nil
}

func parseDiffJSON(data []byte) ([]domain.DiffEntry, error) {
	var entries []domain.DiffEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var raw struct {
			MessageType string `json:"message_type"`
			Path        string `json:"path"`
			Modifier    string `json:"modifier"`
			SizeDiff    int64  `json:"size_diff"`
		}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		if raw.MessageType != "change" {
			continue
		}
		entries = append(entries, domain.DiffEntry{
			Path:     raw.Path,
			Modifier: raw.Modifier,
			SizeDiff: raw.SizeDiff,
		})
	}
	if err := sc.Err(); err != nil {
		return nil, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}
	return entries, nil
}

func parseDiffText(text string) []domain.DiffEntry {
	var entries []domain.DiffEntry
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		if len(parts) != 2 {
			continue
		}
		mod := strings.TrimSpace(parts[0])
		p := strings.TrimSpace(parts[1])
		if p == "" || !isDiffModifier(mod) {
			continue
		}
		entries = append(entries, domain.DiffEntry{
			Path:     p,
			Modifier: mod,
		})
	}
	return entries
}

func isDiffModifier(s string) bool {
	if s == "" || len(s) > 4 {
		return false
	}
	for _, r := range s {
		switch r {
		case '+', '-', 'M', 'U', 'T', '?':
		default:
			return false
		}
	}
	return true
}

func classifyResticError(ctxErr error, exitCode int, stderr string, cause error) error {
	if errors.Is(ctxErr, context.Canceled) || errors.Is(ctxErr, context.DeadlineExceeded) || exitCode == 130 {
		return domain.WrapCodedError(domain.ErrCodeCanceled, cause, nil)
	}
	lower := strings.ToLower(stderr)
	if exitCode == 11 || strings.Contains(lower, "already locked") || strings.Contains(lower, "unable to create lock") {
		return domain.WrapCodedError(domain.ErrCodeEngineRepoLocked, cause, map[string]any{"detail": strings.TrimSpace(stderr)})
	}
	transientNeedles := []string{
		"429", "502", "503", "504",
		"timeout", "timed out", "connection reset", "no such host",
		"tls handshake", "temporary failure", "eof",
	}
	for _, needle := range transientNeedles {
		if strings.Contains(lower, needle) {
			return domain.WrapCodedError(domain.ErrCodeEngineTransient, cause, map[string]any{"detail": strings.TrimSpace(stderr)})
		}
	}
	detail := strings.TrimSpace(stderr)
	if detail == "" && cause != nil {
		detail = cause.Error()
	}
	return domain.WrapCodedError(domain.ErrCodeEngineFailed, cause, map[string]any{"detail": detail})
}

func extractExitCode(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func isUnknownFlagError(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "unknown flag") && strings.Contains(lower, "json")
}

func isMountReady(mountDir string, preDev uint64, hasPreDev bool) bool {
	if hasPreDev {
		if curDev, ok := pathDeviceID(mountDir); ok && curDev != preDev {
			return true
		}
	}
	entries, err := os.ReadDir(mountDir)
	return err == nil && len(entries) > 0
}

func resolveUnmountBin(candidates ...string) string {
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func stopMountProcess(cmd *exec.Cmd, mountDir string, doneCh <-chan error) error {
	var unmountErr error
	switch runtime.GOOS {
	case "linux":
		bin := resolveUnmountBin("/usr/bin/fusermount3", "/bin/fusermount3", "/usr/bin/fusermount", "/bin/fusermount")
		if bin == "" {
			if p, err := exec.LookPath("fusermount3"); err == nil {
				bin = p
			} else if p, err := exec.LookPath("fusermount"); err == nil {
				bin = p
			}
		}
		if bin != "" {
			unmountErr = exec.Command(bin, "-u", "--", filepath.Clean(mountDir)).Run() //nolint:gosec // fixed system fusermount binary with -- separator
		} else {
			unmountErr = fmt.Errorf("fusermount binary not found")
		}
	case "darwin":
		bin := resolveUnmountBin("/sbin/umount", "/usr/sbin/umount")
		if bin == "" {
			bin = "umount"
		}
		unmountErr = exec.Command(bin, "--", filepath.Clean(mountDir)).Run() //nolint:gosec // fixed system umount binary with -- separator
	}
	if cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
	}
	select {
	case err := <-doneCh:
		if unmountErr != nil {
			return unmountErr
		}
		return err
	case <-time.After(3 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		waitErr := <-doneCh
		if unmountErr != nil {
			return unmountErr
		}
		return waitErr
	}
}
