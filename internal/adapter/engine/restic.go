package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

var _ port.SnapshotEngine = (*ResticEngine)(nil)

const (
	//declscope:shared // shared output buffer limits across restic and rcloneMirror
	detailLogHeadBytes = 64 * 1024
	//declscope:shared // shared output buffer limits across restic and rcloneMirror
	detailLogTailBytes = 192 * 1024
	//declscope:shared // shared line length limit across restic and rcloneMirror stream readers
	maxStreamLineBytes = 1024 * 1024
	//declscope:shared // shared output buffer limits across restic and rcloneMirror
	maxStdoutBytes        = 64 * 1024 * 1024
	resticCancelWaitDelay = 10 * time.Second
	rcloneTimeoutOption   = "rclone.timeout=5m"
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
	_, _, err := e.runSubcommand(ctx, spec, passwordCmd, "init", "--json")
	return err
}

// Backup runs restic backup with NUL-delimited file list input and streams NDJSON progress.
func (e *ResticEngine) Backup(
	ctx context.Context,
	spec port.RepoSpec,
	req domain.BackupRequest,
	onProgress func(domain.Progress),
) (domain.BackupResult, error) {
	filesPath, cleanup, err := writeFilesList(e.runtimeDir, req.Files)
	if err != nil {
		return domain.BackupResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}
	defer cleanup()

	subArgs := appendTagArgs([]string{"backup", "--json", "--files-from-raw=" + filesPath}, req.Tags)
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
	configureResticCancel(cmd)
	cmd.Env = buildResticEnv(spec)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return domain.BackupResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": domain.RedactSecrets(err.Error())})
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return domain.BackupResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": domain.RedactSecrets(err.Error())})
	}

	if err := cmd.Start(); err != nil {
		return domain.BackupResult{}, classifyResticErrorForRepo(spec.URI, "backup", ctx.Err(), -1, "", err)
	}

	var (
		res   domain.BackupResult
		logMu sync.Mutex
	)
	detailLog := domain.NewJSONLogBuffer(detailLogHeadBytes, detailLogTailBytes)
	nonJSONStdout := newHeadTailBuffer(8*1024, 24*1024)
	rawStderrBuf := newHeadTailBuffer(detailLogHeadBytes, detailLogTailBytes)

	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		stderrReader := io.TeeReader(stderr, rawStderrBuf)
		// restic backup --json emits file-read error NDJSON events to stderr rather than stdout.
		_ = readBoundedLines(stderrReader, func(rawLine []byte) {
			line := bytes.TrimSpace(rawLine)
			if len(line) == 0 {
				return
			}
			now := time.Now().UTC()
			ev, parseErr := parseBackupNDJSONBytes(line)
			if parseErr == nil && ev.kind == backupEventError {
				logMu.Lock()
				res.SkippedCount++
				detailLog.WriteEntry(domain.JSONLogEntry{
					Time:   now.Format(time.RFC3339Nano),
					Level:  domain.LogLevelError,
					Source: domain.LogSourceRestic,
					Event:  "file_error",
					Stream: "stderr",
					Item:   ev.errorItem,
					Msg:    ev.errorMsg,
				})
				logMu.Unlock()
				return
			}
			normalized := domain.NormalizeJSONLLine(string(line), domain.LogSourceRestic, domain.LogLevelError, "stderr", "", now)
			logMu.Lock()
			detailLog.WriteLine(normalized)
			logMu.Unlock()
		})
		_, _ = io.Copy(io.Discard, stderrReader)
	}()

	readErr := readBoundedLines(stdout, func(rawLine []byte) {
		line := bytes.TrimSpace(rawLine)
		if len(line) == 0 {
			return
		}
		ev, parseErr := parseBackupNDJSONBytes(line)
		if parseErr != nil {
			_, _ = nonJSONStdout.Write(line)
			_, _ = nonJSONStdout.Write([]byte("\n"))
			return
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
			logMu.Lock()
			res.SkippedCount++
			detailLog.WriteEntry(domain.JSONLogEntry{
				Time:   time.Now().UTC().Format(time.RFC3339Nano),
				Level:  domain.LogLevelError,
				Source: domain.LogSourceRestic,
				Event:  "file_error",
				Stream: "stdout",
				Item:   ev.errorItem,
				Msg:    ev.errorMsg,
			})
			logMu.Unlock()
		}
	})
	_, _ = io.Copy(io.Discard, stdout)
	<-stderrDone
	waitErr := cmd.Wait()

	res.DetailLog = detailLog.String()

	if waitErr != nil {
		exitCode := extractExitCode(waitErr)
		// Restic exits with code 3 when some source files could not be read but a snapshot was still created.
		if exitCode == 3 && res.SnapshotID != "" {
			if readErr != nil {
				return res, domain.WrapCodedError(domain.ErrCodeEngineFailed, readErr, map[string]any{"detail": readErr.Error()})
			}
			if res.SkippedCount == 0 {
				res.SkippedCount = 1
			}
			if res.DetailLog == "" {
				msg := strings.TrimSpace(rawStderrBuf.String())
				if msg == "" {
					msg = "restic exited with code 3: some source files could not be read"
				}
				detailLog.WriteEntry(domain.JSONLogEntry{
					Time:   time.Now().UTC().Format(time.RFC3339Nano),
					Level:  domain.LogLevelWarn,
					Source: domain.LogSourceRestic,
					Event:  "partial_backup",
					Msg:    msg,
				})
				res.DetailLog = detailLog.String()
			}
			return res, nil
		}
		errOutput := rawStderrBuf.String()
		if strings.TrimSpace(errOutput) == "" && nonJSONStdout.Len() > 0 {
			errOutput = nonJSONStdout.String()
		}
		return res, classifyResticErrorForRepo(spec.URI, "backup", ctx.Err(), exitCode, errOutput, waitErr)
	}
	if readErr != nil {
		return res, domain.WrapCodedError(domain.ErrCodeEngineFailed, readErr, map[string]any{"detail": readErr.Error()})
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
	var snaps []domain.SnapshotInfo
	err := e.runSubcommandStream(ctx, spec, passwordCmd, func(r io.Reader) error {
		var parseErr error
		snaps, parseErr = parseSnapshotsJSONStream(r)
		return parseErr
	}, appendTagArgs([]string{"snapshots", "--json"}, tags)...)
	if err != nil {
		return nil, err
	}
	return snaps, nil
}

// Forget applies retention policy and enforces min_keep_guard before destructive removal.
func (e *ResticEngine) Forget(
	ctx context.Context,
	spec port.RepoSpec,
	req domain.ForgetRequest,
) (domain.ForgetResult, error) {
	if req.Retention.GroupBy != "" && !isValidGroupBy(req.Retention.GroupBy) {
		return domain.ForgetResult{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{"field": "retention.group_by"})
	}
	runForget := func(dryRun bool) (domain.ForgetResult, error) {
		subArgs := []string{"forget", "--json"}
		if req.Retention.GroupBy != "" {
			subArgs = append(subArgs, "--group-by="+req.Retention.GroupBy)
		}
		for _, kv := range []struct {
			flag string
			val  int
		}{
			{"--keep-last=", req.Retention.KeepLast},
			{"--keep-daily=", req.Retention.KeepDaily},
			{"--keep-weekly=", req.Retention.KeepWeekly},
			{"--keep-monthly=", req.Retention.KeepMonthly},
		} {
			if kv.val > 0 {
				subArgs = append(subArgs, kv.flag+strconv.Itoa(kv.val))
			}
		}
		subArgs = appendTagArgs(subArgs, req.Tags)
		if dryRun {
			subArgs = append(subArgs, "--dry-run")
		}
		var res domain.ForgetResult
		err := e.runSubcommandStream(ctx, spec, req.PasswordCmd, func(r io.Reader) error {
			var parseErr error
			res, parseErr = parseForgetJSONStream(r)
			return parseErr
		}, subArgs...)
		if err != nil {
			return domain.ForgetResult{}, err
		}
		return res, nil
	}

	if req.Retention.MinKeepGuard >= 1 {
		preview, err := runForget(true)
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
	return runForget(req.DryRun)
}

// Prune removes unreferenced pack data from the repository.
func (e *ResticEngine) Prune(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error {
	_, _, err := e.runSubcommand(ctx, spec, passwordCmd, "prune")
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
	cmd := exec.CommandContext(ctx, e.binaryPath, args...) //nolint:gosec // validated restic binary with -- separators and sanitized env
	configureResticCancel(cmd)
	cmd.Env = buildResticEnv(spec)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return domain.CheckResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": domain.RedactSecrets(err.Error())})
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return domain.CheckResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": domain.RedactSecrets(err.Error())})
	}
	if err := cmd.Start(); err != nil {
		return domain.CheckResult{}, classifyResticErrorForRepo(spec.URI, "check", ctx.Err(), -1, "", err)
	}

	var logMu sync.Mutex
	detailLog := domain.NewJSONLogBuffer(detailLogHeadBytes, detailLogTailBytes)
	rawStderrBuf := newHeadTailBuffer(detailLogHeadBytes, detailLogTailBytes)

	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		stderrReader := io.TeeReader(stderr, rawStderrBuf)
		_ = readBoundedLines(stderrReader, func(rawLine []byte) {
			line := bytes.TrimSpace(rawLine)
			if len(line) == 0 {
				return
			}
			logMu.Lock()
			detailLog.WriteEntry(domain.JSONLogEntry{
				Time:   time.Now().UTC().Format(time.RFC3339Nano),
				Level:  domain.LogLevelError,
				Source: domain.LogSourceRestic,
				Event:  "check",
				Stream: "stderr",
				Msg:    string(line),
			})
			logMu.Unlock()
		})
		_, _ = io.Copy(io.Discard, stderrReader)
	}()

	readErr := readBoundedLines(stdout, func(rawLine []byte) {
		line := bytes.TrimSpace(rawLine)
		if len(line) == 0 {
			return
		}
		logMu.Lock()
		detailLog.WriteEntry(domain.JSONLogEntry{
			Time:   time.Now().UTC().Format(time.RFC3339Nano),
			Level:  domain.LogLevelInfo,
			Source: domain.LogSourceRestic,
			Event:  "check",
			Stream: "stdout",
			Msg:    string(line),
		})
		logMu.Unlock()
	})
	_, _ = io.Copy(io.Discard, stdout)
	<-stderrDone
	waitErr := cmd.Wait()

	var runErr error
	if waitErr != nil {
		runErr = classifyResticErrorForRepo(spec.URI, "check", ctx.Err(), extractExitCode(waitErr), rawStderrBuf.String(), waitErr)
	} else if readErr != nil {
		runErr = domain.WrapCodedError(domain.ErrCodeEngineFailed, readErr, map[string]any{"detail": readErr.Error()})
	}
	return domain.CheckResult{Passed: runErr == nil, Subset: req.ReadDataSubset, DetailLog: detailLog.String()}, runErr
}

// ListLocks returns all lock objects currently present in the repository without acquiring a lock.
func (e *ResticEngine) ListLocks(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
) ([]domain.LockInfo, error) {
	stdout, _, err := e.runSubcommand(ctx, spec, passwordCmd, "list", "locks", "--no-lock", "-q")
	if err != nil {
		return nil, err
	}

	var ids []string
	var idErr error
	forEachTrimmedLine(stdout, func(line []byte) bool {
		id := string(line)
		if !lockIDRe.MatchString(id) {
			idErr = domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": "invalid lock identifier returned by repository"})
			return false
		}
		ids = append(ids, id)
		return true
	})
	if idErr != nil || len(ids) == 0 {
		return nil, idErr
	}

	const maxLockInspectConcurrency = 8
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	locks := make([]domain.LockInfo, len(ids))
	sem := make(chan struct{}, min(maxLockInspectConcurrency, len(ids)))
	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	setErr := func(err error) {
		errOnce.Do(func() { firstErr = err; cancel() })
	}
	for i, id := range ids {
		wg.Add(1)
		go func(idx int, lockID string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-workerCtx.Done():
				return
			}
			lockOut, _, runErr := e.runSubcommand(workerCtx, spec, passwordCmd, "cat", "lock", "--no-lock", "--json", "--", lockID)
			if runErr != nil {
				if isDisappearedLockError(runErr) {
					return
				}
				setErr(runErr)
				return
			}
			trimmedLock := bytes.TrimSpace(lockOut)
			if len(trimmedLock) == 0 {
				setErr(domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{
					"detail": fmt.Sprintf("parse lock %s: empty lock output", lockID),
				}))
				return
			}
			var raw struct {
				Time      time.Time `json:"time"`
				Exclusive bool      `json:"exclusive"`
				Hostname  string    `json:"hostname"`
				PID       int       `json:"pid"`
			}
			if uErr := json.Unmarshal(trimmedLock, &raw); uErr != nil {
				setErr(domain.WrapCodedError(domain.ErrCodeEngineFailed, uErr, map[string]any{
					"detail": fmt.Sprintf("parse lock %s: %v", lockID, uErr),
				}))
				return
			}
			locks[idx] = domain.LockInfo{
				ID: lockID, Hostname: raw.Hostname, PID: raw.PID, CreatedAt: raw.Time, Exclusive: raw.Exclusive,
			}
		}(i, id)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	validLocks := make([]domain.LockInfo, 0, len(locks))
	for _, l := range locks {
		if l.ID != "" {
			validLocks = append(validLocks, l)
		}
	}
	return validLocks, nil
}

// Unlock removes stale locks from the repository without using --remove-all.
func (e *ResticEngine) Unlock(ctx context.Context, spec port.RepoSpec, passwordCmd []string) error {
	_, _, err := e.runSubcommand(ctx, spec, passwordCmd, "unlock")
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
	var entries []domain.FileEntry
	err := e.runSubcommandStream(ctx, spec, passwordCmd, func(r io.Reader) error {
		var parseErr error
		entries, parseErr = parseListFilesNDJSONStream(r)
		return parseErr
	}, "ls", "--json", "--", snapshotID)
	if err != nil {
		return nil, err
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
	stdout, stderr, runErr := e.runSubcommand(ctx, spec, passwordCmd, "diff", "--json", "--", fromID, toID)
	if runErr == nil {
		entries := parseDiffJSON(stdout)
		if len(entries) == 0 && !bytes.Contains(stdout, []byte(`"message_type"`)) && len(bytes.TrimSpace(stdout)) > 0 {
			return parseDiffText(string(stdout)), nil
		}
		return entries, nil
	}
	if !isUnknownFlagError(stderr) {
		return nil, runErr
	}
	stdout, _, err := e.runSubcommand(ctx, spec, passwordCmd, "diff", "--", fromID, toID)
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
			subArgs = append(subArgs, "--include="+escapeResticGlob(inc))
		}
	}
	subArgs = append(subArgs, "--", req.SnapshotID)
	_, _, err := e.runSubcommand(ctx, spec, req.PasswordCmd, subArgs...)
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
	stderrBuf := newHeadTailBuffer(detailLogHeadBytes, detailLogTailBytes)
	cmd.Stderr = stderrBuf
	if err := cmd.Start(); err != nil {
		return nil, classifyResticErrorForRepo(spec.URI, "mount", ctx.Err(), -1, stderrBuf.String(), err)
	}

	doneCh := make(chan error, 1)
	go func() { doneCh <- cmd.Wait() }()

	readyDeadline := time.NewTimer(8 * time.Second)
	defer readyDeadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for !isMountReady(mountDir, preDev, hasPreDev) {
		select {
		case <-ctx.Done():
			_ = stopMountProcess(cmd, mountDir, doneCh, true)
			return nil, classifyResticErrorForRepo(spec.URI, "mount", ctx.Err(), -1, stderrBuf.String(), ctx.Err())
		case waitErr := <-doneCh:
			return nil, classifyResticErrorForRepo(spec.URI, "mount", ctx.Err(), extractExitCode(waitErr), stderrBuf.String(), waitErr)
		case <-readyDeadline.C:
			_ = stopMountProcess(cmd, mountDir, doneCh, true)
			return nil, domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{
				"detail": "timed out waiting for FUSE mount readiness",
			})
		case <-ticker.C:
		}
	}

	var (
		unmountMu sync.Mutex
		unmounted bool
	)
	return func() error {
		unmountMu.Lock()
		defer unmountMu.Unlock()
		if unmounted {
			return nil
		}
		if err := stopMountProcess(cmd, mountDir, doneCh, false); err != nil {
			return err
		}
		unmounted = true
		return nil
	}, nil
}

func appendTagArgs(dst, tags []string) []string {
	for _, tag := range tags {
		if tag != "" {
			dst = append(dst, "--tag="+tag)
		}
	}
	return dst
}

func (e *ResticEngine) runSubcommand(ctx context.Context, spec port.RepoSpec, passwordCmd []string, subArgs ...string) ([]byte, string, error) {
	stdout, stderr, _, err := e.runSubcommandWithMeta(ctx, spec, passwordCmd, subArgs...)
	return stdout, stderr, err
}

func (e *ResticEngine) runSubcommandWithMeta(ctx context.Context, spec port.RepoSpec, passwordCmd []string, subArgs ...string) ([]byte, string, bool, error) {
	args, err := e.commandArgs(spec, passwordCmd, subArgs...)
	if err != nil {
		return nil, "", false, err
	}
	subcmd := ""
	if len(subArgs) > 0 {
		subcmd = subArgs[0]
	}
	return e.run(ctx, spec, subcmd, args)
}

func (e *ResticEngine) runSubcommandStream(
	ctx context.Context,
	spec port.RepoSpec,
	passwordCmd []string,
	parseFn func(io.Reader) error,
	subArgs ...string,
) error {
	args, err := e.commandArgs(spec, passwordCmd, subArgs...)
	if err != nil {
		return err
	}
	subcmd := ""
	if len(subArgs) > 0 {
		subcmd = subArgs[0]
	}
	return e.runStream(ctx, spec, subcmd, args, parseFn)
}

func (e *ResticEngine) runStream(
	ctx context.Context,
	spec port.RepoSpec,
	subcmd string,
	args []string,
	parseFn func(io.Reader) error,
) error {
	cmd := exec.CommandContext(ctx, e.binaryPath, args...) //nolint:gosec // validated restic binary with -- separators and sanitized env
	configureResticCancel(cmd)
	cmd.Env = buildResticEnv(spec)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": domain.RedactSecrets(err.Error())})
	}
	stderrBuf := newHeadTailBuffer(detailLogHeadBytes, detailLogTailBytes)
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		return classifyResticErrorForRepo(spec.URI, subcmd, ctx.Err(), -1, stderrBuf.String(), err)
	}

	var parseErr error
	if parseFn != nil {
		parseErr = parseFn(stdout)
	}
	_, _ = io.Copy(io.Discard, stdout)

	waitErr := cmd.Wait()
	if waitErr != nil {
		return classifyResticErrorForRepo(spec.URI, subcmd, ctx.Err(), extractExitCode(waitErr), stderrBuf.String(), waitErr)
	}
	return parseErr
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
	if strings.HasPrefix(spec.URI, "rclone:") {
		args = append(args, "-o", rcloneTimeoutOption)
		if spec.RcloneConnections > 0 {
			args = append(args, "-o", "rclone.connections="+strconv.Itoa(spec.RcloneConnections))
		}
		if e.rclonePath != "" {
			// restic parses -o with pflag CSV (StringSlice) and splits rclone.program using POSIX-style quoting.
			rcloneProg := strings.ReplaceAll(e.rclonePath, "\\", "/")
			opt := "rclone.program=" + shellQuoteJoinForOS([]string{rcloneProg}, "linux")
			args = append(args, "-o", quotePflagCSV(opt))
		}
	}
	return append(args, subArgs...), nil
}

func (e *ResticEngine) run(ctx context.Context, spec port.RepoSpec, subcmd string, args []string) ([]byte, string, bool, error) {
	cmd := exec.CommandContext(ctx, e.binaryPath, args...) //nolint:gosec // validated restic binary with -- separators and sanitized env
	configureResticCancel(cmd)
	cmd.Env = buildResticEnv(spec)

	stdoutBuf := newLimitedBuffer(maxStdoutBytes)
	stderrBuf := newHeadTailBuffer(detailLogHeadBytes, detailLogTailBytes)
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	if err := cmd.Run(); err != nil {
		return stdoutBuf.Bytes(), stderrBuf.String(), stdoutBuf.Truncated(), classifyResticErrorForRepo(spec.URI, subcmd, ctx.Err(), extractExitCode(err), stderrBuf.String(), err)
	}
	return stdoutBuf.Bytes(), stderrBuf.String(), stdoutBuf.Truncated(), nil
}

//declscope:shared // shared bounded line reader across restic and rcloneMirror
func readBoundedLines(r io.Reader, fn func(line []byte)) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var accum []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(chunk) > 0 && len(accum) < maxStreamLineBytes {
				take := min(len(chunk), maxStreamLineBytes-len(accum))
				accum = append(accum, chunk[:take]...)
			}
			continue
		}
		var line []byte
		if len(accum) > 0 {
			if len(chunk) > 0 && len(accum) < maxStreamLineBytes {
				take := min(len(chunk), maxStreamLineBytes-len(accum))
				accum = append(accum, chunk[:take]...)
			}
			line = accum
		} else if len(chunk) > maxStreamLineBytes {
			line = chunk[:maxStreamLineBytes]
		} else {
			line = chunk
		}
		if len(line) > 0 {
			fn(line)
		}
		accum = accum[:0]
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

//declscope:shared // shared bounded stdout buffer across restic and rcloneMirror
func newLimitedBuffer(limit int) *limitedBuffer { return &limitedBuffer{limit: limit} }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	total := len(p)
	if l.buf.Len() < l.limit {
		if rem := l.limit - l.buf.Len(); len(p) > rem {
			p = p[:rem]
			l.truncated = true
		}
		_, _ = l.buf.Write(p)
	} else if len(p) > 0 {
		l.truncated = true
	}
	return total, nil
}

func (l *limitedBuffer) Bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Clone(l.buf.Bytes())
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func (l *limitedBuffer) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Len()
}

func (l *limitedBuffer) Truncated() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.truncated
}

//declscope:shared // shared graceful interrupt cancellation across restic and rcloneMirror
func configureResticCancel(cmd *exec.Cmd) {
	cmd.WaitDelay = resticCancelWaitDelay
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if runtime.GOOS == "windows" {
			return cmd.Process.Kill()
		}
		return cmd.Process.Signal(os.Interrupt)
	}
}

type headTailBuffer struct {
	headLimit int
	tailLimit int
	head      []byte
	tail      []byte
	tailPos   int
	tailFull  bool
	omitted   int64
}

//declscope:shared // shared head-tail stderr buffer across restic and rcloneMirror
func newHeadTailBuffer(headLimit, tailLimit int) *headTailBuffer {
	return &headTailBuffer{
		headLimit: headLimit,
		tailLimit: tailLimit,
	}
}

func (b *headTailBuffer) Write(p []byte) (int, error) {
	total := len(p)
	if len(b.head) < b.headLimit {
		take := min(len(p), b.headLimit-len(b.head))
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	if len(p) == 0 {
		return total, nil
	}
	if b.tailLimit <= 0 {
		b.omitted += int64(len(p))
		return total, nil
	}
	if len(p) >= b.tailLimit {
		if b.tailFull {
			b.omitted += int64(b.tailLimit)
		} else {
			b.omitted += int64(len(b.tail))
		}
		drop := len(p) - b.tailLimit
		b.omitted += int64(drop)
		b.tail = append(b.tail[:0], p[drop:]...)
		b.tailPos = 0
		b.tailFull = true
		return total, nil
	}
	if !b.tailFull {
		space := b.tailLimit - len(b.tail)
		if len(p) <= space {
			b.tail = append(b.tail, p...)
			if len(b.tail) == b.tailLimit {
				b.tailFull = true
				b.tailPos = 0
			}
			return total, nil
		}
		b.tail = append(b.tail, p[:space]...)
		p = p[space:]
		b.tailFull = true
		b.tailPos = 0
	}
	for len(p) > 0 {
		n := copy(b.tail[b.tailPos:], p)
		b.tailPos = (b.tailPos + n) % b.tailLimit
		b.omitted += int64(n)
		p = p[n:]
	}
	return total, nil
}

func (b *headTailBuffer) Len() int {
	if b.tailFull {
		return len(b.head) + b.tailLimit
	}
	return len(b.head) + len(b.tail)
}

func (b *headTailBuffer) Bytes() []byte {
	if b.omitted == 0 {
		out := make([]byte, 0, len(b.head)+len(b.tail))
		out = append(out, b.head...)
		out = append(out, b.tail...)
		return out
	}
	head := trimIncompleteUTF8Suffix(b.head)
	tail := make([]byte, 0, b.tailLimit)
	if b.tailFull {
		tail = append(tail, b.tail[b.tailPos:]...)
		tail = append(tail, b.tail[:b.tailPos]...)
	} else {
		tail = append(tail, b.tail...)
	}
	tail = trimIncompleteUTF8Prefix(tail)
	marker := fmt.Sprintf("\n... [truncated %d bytes] ...\n", b.omitted)
	out := make([]byte, 0, len(head)+len(marker)+len(tail))
	out = append(out, head...)
	out = append(out, marker...)
	out = append(out, tail...)
	return out
}

func (b *headTailBuffer) String() string {
	return string(b.Bytes())
}

func trimIncompleteUTF8Suffix(data []byte) []byte {
	for i := 1; i <= 4 && i <= len(data); i++ {
		r, size := utf8.DecodeLastRune(data)
		if r != utf8.RuneError || size != 1 {
			return data
		}
		if utf8.Valid(data[len(data)-i:]) {
			return data
		}
		start := len(data) - i
		if utf8.RuneStart(data[start]) {
			return data[:start]
		}
	}
	return data
}

func trimIncompleteUTF8Prefix(data []byte) []byte {
	for len(data) > 0 && !utf8.RuneStart(data[0]) {
		data = data[1:]
	}
	return data
}

func isValidGroupBy(groupBy string) bool {
	if groupBy == "" {
		return false
	}
	for p := range strings.SplitSeq(groupBy, ",") {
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
	"DBUS_SESSION_BUS_ADDRESS": true,
	"SYSTEMROOT":               true, "APPDATA": true, "LOCALAPPDATA": true, "USERPROFILE": true,
	"GODEBUG": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true,
}

//declscope:shared // shared case-insensitive env setter on Windows across engine tools
func setEnvKey(envMap map[string]string, key, value string) {
	if runtime.GOOS == "windows" {
		for k := range envMap {
			if strings.EqualFold(k, key) && k != key {
				delete(envMap, k)
			}
		}
	}
	envMap[key] = value
}

//declscope:shared // shared sanitized parent environment builder across engine tools
func buildSanitizedParentEnvMap() map[string]string {
	envMap := make(map[string]string)
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && (allowedParentEnvKeys[strings.ToUpper(k)] || allowedParentEnvKeys[k]) {
			setEnvKey(envMap, k, v)
		}
	}
	return envMap
}

//declscope:shared // shared sanitized environment builder across restic and rcloneMirror
func buildResticEnv(spec port.RepoSpec) []string {
	envMap := buildSanitizedParentEnvMap()
	for k, v := range spec.Env {
		setEnvKey(envMap, k, v)
	}
	setEnvKey(envMap, "LC_ALL", "C")
	setEnvKey(envMap, "LANG", "C")
	setEnvKey(envMap, "RESTIC_PROGRESS_FPS", "2")
	setEnvKey(envMap, "RESTIC_REPOSITORY", spec.URI)

	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}

func shellQuoteJoin(parts []string) string { return shellQuoteJoinForOS(parts, runtime.GOOS) }

func shellQuoteJoinForOS(parts []string, goos string) string {
	quoted := make([]string, len(parts))
	for i, p := range parts {
		switch {
		case isShellSafeToken(p):
			quoted[i] = p
		case goos == "windows":
			quoted[i] = escapeWindowsCommandArg(p)
		case !strings.ContainsRune(p, '\''):
			quoted[i] = "'" + p + "'"
		default:
			// restic's command splitter does not concatenate adjacent POSIX quoted segments ('a'\''b').
			quoted[i] = escapeDoubleQuotedArg(p)
		}
	}
	return strings.Join(quoted, " ")
}

func escapeDoubleQuotedArg(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' || s[i] == '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('"')
	return b.String()
}

func quotePflagCSV(s string) string {
	if !strings.ContainsAny(s, ",\"\r\n") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func escapeResticGlob(pattern string) string {
	return escapeResticGlobForOS(pattern, runtime.GOOS)
}

func escapeResticGlobForOS(pattern, goos string) string {
	var b strings.Builder
	b.Grow(len(pattern))
	if goos == "windows" {
		// Go's filepath.Match disables backslash escaping on Windows; bracket classes match literal metacharacters.
		for i := 0; i < len(pattern); i++ {
			switch pattern[i] {
			case '[', '*', '?':
				b.WriteByte('[')
				b.WriteByte(pattern[i])
				b.WriteByte(']')
			default:
				b.WriteByte(pattern[i])
			}
		}
		return b.String()
	}
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\', '*', '?', '[', ']':
			b.WriteByte('\\')
		}
		b.WriteByte(pattern[i])
	}
	return b.String()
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
			for range backslashes*2 + 1 {
				b.WriteByte('\\')
			}
			b.WriteByte('"')
			backslashes = 0
		default:
			for range backslashes {
				b.WriteByte('\\')
			}
			backslashes = 0
			b.WriteByte(s[i])
		}
	}
	for range backslashes * 2 {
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
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			cleanup()
		}
	}()

	if err := f.Chmod(0o600); err != nil {
		return "", nil, err
	}
	w := bufio.NewWriter(f)
	for _, p := range files {
		if strings.IndexByte(p, 0) >= 0 {
			return "", nil, fmt.Errorf("file path contains NUL byte")
		}
		if _, err := w.WriteString(p); err != nil {
			return "", nil, err
		}
		if err := w.WriteByte(0); err != nil {
			return "", nil, err
		}
	}
	if err := w.Flush(); err != nil {
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		return "", nil, err
	}
	ok = true
	return path, cleanup, nil
}

func classifyResticError(ctxErr error, exitCode int, stderr string, cause error) error {
	return classifyResticErrorWithContext("", ctxErr, exitCode, stderr, cause)
}

func formatResticErrorDetail(subcmd string, exitCode int, detail string) string {
	if subcmd == "" {
		return detail
	}
	prefix := "restic " + subcmd
	if exitCode >= 0 {
		prefix = fmt.Sprintf("restic %s (exit %d)", subcmd, exitCode)
	}
	if detail == "" {
		return prefix
	}
	return prefix + ": " + detail
}

func isDisappearedLockError(err error) bool {
	lower := strings.ToLower(domain.ErrorDetail(err))
	for _, needle := range []string{"no such file", "does not exist", "not found"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func classifyResticErrorWithContext(subcmd string, ctxErr error, exitCode int, stderr string, cause error) error {
	return classifyResticErrorForRepo("", subcmd, ctxErr, exitCode, stderr, cause)
}

//declscope:shared // shared error classifier across restic and rcloneMirror
func classifyResticErrorForRepo(repoURI, subcmd string, ctxErr error, exitCode int, stderr string, cause error) error {
	trimmed := strings.TrimSpace(domain.RedactSecrets(stderr))
	if errors.Is(ctxErr, context.Canceled) || exitCode == 130 {
		var params map[string]any
		if trimmed != "" {
			params = map[string]any{"detail": formatResticErrorDetail(subcmd, exitCode, trimmed)}
		}
		return domain.WrapCodedError(domain.ErrCodeCanceled, cause, params)
	}
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		detail := trimmed
		if detail == "" && cause != nil {
			detail = domain.RedactSecrets(cause.Error())
		}
		if detail == "" {
			detail = context.DeadlineExceeded.Error()
		}
		return domain.WrapCodedError(domain.ErrCodeEngineTransient, cause, map[string]any{"detail": formatResticErrorDetail(subcmd, exitCode, detail)})
	}
	lower := strings.ToLower(strings.TrimSpace(stderr))
	if exitCode == 10 || strings.Contains(lower, "is there a repository at the following location") || strings.Contains(lower, "repository does not exist") {
		return domain.WrapCodedError(domain.ErrCodeEngineRepoNotFound, cause, map[string]any{"detail": formatResticErrorDetail(subcmd, exitCode, trimmed)})
	}
	if exitCode == 11 || strings.Contains(lower, "already locked") || strings.Contains(lower, "unable to create lock") {
		return domain.WrapCodedError(domain.ErrCodeEngineRepoLocked, cause, map[string]any{"detail": formatResticErrorDetail(subcmd, exitCode, trimmed)})
	}
	if repoURI == "" || strings.HasPrefix(strings.ToLower(repoURI), "rclone:") {
		if code, ok := classifyGDriveErrorCode(lower, false); ok {
			return domain.WrapCodedError(code, cause, map[string]any{"detail": formatResticErrorDetail(subcmd, exitCode, trimmed)})
		}
	}
	if isTransientNetworkError(lower) {
		return domain.WrapCodedError(domain.ErrCodeEngineTransient, cause, map[string]any{"detail": formatResticErrorDetail(subcmd, exitCode, trimmed)})
	}
	if trimmed == "" && cause != nil {
		trimmed = domain.RedactSecrets(cause.Error())
	}
	return domain.WrapCodedError(domain.ErrCodeEngineFailed, cause, map[string]any{"detail": formatResticErrorDetail(subcmd, exitCode, trimmed)})
}

//declscope:shared // shared exit code extractor across restic and rcloneMirror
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

func stopMountProcess(cmd *exec.Cmd, mountDir string, doneCh <-chan error, forceKillOnUnmountErr bool) error {
	var unmountErr error
	unmountCtx, cancel := context.WithTimeout(context.Background(), resticCancelWaitDelay)
	defer cancel()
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
			unmountErr = exec.CommandContext(unmountCtx, bin, "-u", "--", filepath.Clean(mountDir)).Run() //nolint:gosec // fixed system fusermount binary with -- separator
		} else {
			unmountErr = fmt.Errorf("fusermount binary not found")
		}
	case "darwin":
		bin := resolveUnmountBin("/sbin/umount", "/usr/sbin/umount")
		if bin == "" {
			bin = "umount"
		}
		unmountErr = exec.CommandContext(unmountCtx, bin, "--", filepath.Clean(mountDir)).Run() //nolint:gosec // fixed system umount binary with -- separator
	}
	if unmountErr != nil && !forceKillOnUnmountErr {
		return unmountErr
	}
	if unmountErr == nil {
		select {
		case waitErr := <-doneCh:
			_ = waitErr
			return nil
		case <-time.After(1 * time.Second):
		}
	}
	if cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
	}
	select {
	case waitErr := <-doneCh:
		_ = waitErr
		return unmountErr
	case <-time.After(3 * time.Second):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		waitErr := <-doneCh
		_ = waitErr
		return unmountErr
	}
}
