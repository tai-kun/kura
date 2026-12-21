package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

const defaultMirrorMaxDelete = 5000

// RcloneMirror implements port.RepoMirror using the external rclone binary.
type RcloneMirror struct {
	rclonePath string
}

// NewRcloneMirror creates an RcloneMirror using the specified rclone binary path.
func NewRcloneMirror(rclonePath string) *RcloneMirror {
	if strings.TrimSpace(rclonePath) == "" {
		rclonePath = "rclone"
	}
	return &RcloneMirror{rclonePath: rclonePath}
}

type rcloneJSONLogEntry struct {
	Level  string `json:"level"`
	Msg    string `json:"msg"`
	Object string `json:"object"`
	Stats  *struct {
		Bytes       int64   `json:"bytes"`
		TotalBytes  int64   `json:"totalBytes"`
		Speed       float64 `json:"speed"`
		Transfers   int64   `json:"transfers"`
		Checks      int64   `json:"checks"`
		Deletes     int64   `json:"deletes"`
		UpdatedDirs int64   `json:"updatedDirs"`
	} `json:"stats"`
}

type rcloneMirrorStatsTracker struct {
	bytes          int64
	totalBytes     int64
	transfers      int64
	checks         int64
	deletes        int64
	updatedDirs    int64
	copiedNew      int64
	copiedReplaced int64
	copiedOther    int64
	deletedEvents  int64
}

func (t *rcloneMirrorStatsTracker) consumeLine(line []byte) (domain.Progress, bool) {
	var entry rcloneJSONLogEntry
	if err := json.Unmarshal(line, &entry); err != nil {
		return domain.Progress{}, false
	}

	if entry.Stats != nil {
		t.bytes = entry.Stats.Bytes
		t.totalBytes = entry.Stats.TotalBytes
		t.transfers = entry.Stats.Transfers
		t.checks = entry.Stats.Checks
		t.deletes = entry.Stats.Deletes
		t.updatedDirs = entry.Stats.UpdatedDirs

		pct := 0.0
		if entry.Stats.TotalBytes > 0 {
			pct = float64(entry.Stats.Bytes) / float64(entry.Stats.TotalBytes) * 100.0
			if pct > 100 {
				pct = 100
			}
		}
		return domain.Progress{
			Percent:    pct,
			BytesDone:  entry.Stats.Bytes,
			BytesTotal: entry.Stats.TotalBytes,
			SpeedBps:   int64(entry.Stats.Speed),
		}, true
	}

	if entry.Object == "" {
		return domain.Progress{}, false
	}

	switch {
	case entry.Msg == "Copied (new)":
		t.copiedNew++
	case entry.Msg == "Copied (replaced existing)":
		t.copiedReplaced++
	case strings.HasPrefix(entry.Msg, "Copied ("):
		t.copiedOther++
	case entry.Msg == "Deleted":
		t.deletedEvents++
	}
	return domain.Progress{}, false
}

func (t *rcloneMirrorStatsTracker) summarize(detailLog string) port.MirrorSyncResult {
	filesDeleted := max(t.deletes, t.deletedEvents)
	filesNew := t.copiedNew + t.copiedOther
	filesReplaced := t.copiedReplaced

	if accounted := filesNew + filesReplaced; accounted < t.transfers {
		filesNew += t.transfers - accounted
	}

	filesChanged := filesReplaced + filesDeleted
	// rclone v1.68+ counts directory modtime updates (updatedDirs) inside checks.
	filesUnmodified := max(0, t.checks-t.updatedDirs-filesReplaced-filesDeleted)
	filesTransferred := max(t.transfers, filesNew+filesReplaced)
	totalBytes := max(t.totalBytes, t.bytes)

	return port.MirrorSyncResult{
		FilesTransferred: filesTransferred,
		FilesNew:         filesNew,
		FilesChanged:     filesChanged,
		FilesDeleted:     filesDeleted,
		FilesUnmodified:  filesUnmodified,
		BytesTransferred: t.bytes,
		TotalBytes:       totalBytes,
		DetailLog:        detailLog,
	}
}

// SyncToRemote mirrors the local restic repository to the remote rclone destination via `rclone sync`.
func validateLocalRepoPath(localRepo string) error {
	if localRepo == "" {
		return domain.InvalidField("local_repo_path", "local repository path is required")
	}
	if strings.HasPrefix(localRepo, "-") {
		return domain.InvalidField("local_repo_path", "local repository path must not start with '-'")
	}
	if !filepath.IsAbs(localRepo) {
		return domain.InvalidField("local_repo_path", "local repository path must be absolute")
	}
	return nil
}

func (m *RcloneMirror) SyncToRemote(
	ctx context.Context,
	req port.MirrorSyncRequest,
	onProgress func(domain.Progress),
) (port.MirrorSyncResult, error) {
	localRepo := strings.TrimSpace(req.LocalRepoPath)
	if err := validateLocalRepoPath(localRepo); err != nil {
		return port.MirrorSyncResult{}, err
	}
	if _, err := os.Stat(filepath.Join(localRepo, "config")); err != nil {
		return port.MirrorSyncResult{}, domain.WrapCodedError(
			domain.ErrCodeEngineRepoNotFound,
			err,
			map[string]any{"repo": localRepo, "detail": "local restic repository config missing; aborting mirror sync to protect remote backups"},
		)
	}
	remoteTarget, err := trimRcloneScheme(req.RemoteSpec.URI)
	if err != nil {
		return port.MirrorSyncResult{}, err
	}

	maxDelete := req.MaxDelete
	if maxDelete <= 0 {
		maxDelete = defaultMirrorMaxDelete
	}

	// rclone defaults to NOTICE log level; set --log-level INFO for per-file events
	// and --stats-log-level NOTICE so final stats JSON is always emitted.
	args := []string{
		"sync",
		localRepo,
		remoteTarget,
		"--fast-list",
		"--tpslimit", "10",
		"--tpslimit-burst", "10",
		"--drive-pacer-min-sleep", "100ms",
		"--transfers", "4",
		"--checkers", "8",
		"--max-delete", fmt.Sprintf("%d", maxDelete),
		"--use-json-log",
		"--log-level", "INFO",
		"--stats", "1s",
		"--stats-log-level", "NOTICE",
	}
	if req.UploadLimitKiB > 0 {
		args = append(args, "--bwlimit", fmt.Sprintf("%dk", req.UploadLimitKiB))
	}

	return m.runRclone(ctx, "sync", req.RemoteSpec, args, onProgress)
}

// PullFromRemote copies the remote encrypted restic repository to a local directory via `rclone copy`.
func (m *RcloneMirror) PullFromRemote(
	ctx context.Context,
	req port.MirrorPullRequest,
	onProgress func(domain.Progress),
) (port.MirrorSyncResult, error) {
	localRepo := strings.TrimSpace(req.LocalRepoPath)
	if err := validateLocalRepoPath(localRepo); err != nil {
		return port.MirrorSyncResult{}, err
	}
	if err := os.MkdirAll(localRepo, 0o750); err != nil {
		return port.MirrorSyncResult{}, domain.WrapCodedError(
			domain.ErrCodeEngineFailed,
			err,
			map[string]any{"repo": localRepo, "detail": err.Error()},
		)
	}
	remoteTarget, err := trimRcloneScheme(req.RemoteSpec.URI)
	if err != nil {
		return port.MirrorSyncResult{}, err
	}

	args := []string{
		"copy",
		remoteTarget,
		localRepo,
		"--fast-list",
		"--tpslimit", "10",
		"--tpslimit-burst", "10",
		"--drive-pacer-min-sleep", "100ms",
		"--transfers", "4",
		"--checkers", "8",
		"--use-json-log",
		"--log-level", "INFO",
		"--stats", "1s",
		"--stats-log-level", "NOTICE",
	}
	if req.UploadLimitKiB > 0 {
		args = append(args, "--bwlimit", fmt.Sprintf("%dk", req.UploadLimitKiB))
	}

	return m.runRclone(ctx, "pull", req.RemoteSpec, args, onProgress)
}

func trimRcloneScheme(uri string) (string, error) {
	trimmed := strings.TrimSpace(uri)
	if !strings.HasPrefix(trimmed, "rclone:") {
		return "", domain.InvalidField("remote_spec.uri", "expected rclone: repository URI")
	}
	target := strings.TrimPrefix(trimmed, "rclone:")
	if strings.TrimSpace(target) == "" {
		return "", domain.InvalidField("remote_spec.uri", "empty rclone remote target")
	}
	if strings.HasPrefix(strings.TrimSpace(target), "-") {
		return "", domain.InvalidField("remote_spec.uri", "rclone remote target must not start with '-'")
	}
	return target, nil
}

func (m *RcloneMirror) runRclone(
	ctx context.Context,
	op string,
	spec port.RepoSpec,
	args []string,
	onProgress func(domain.Progress),
) (port.MirrorSyncResult, error) {
	cmd := exec.CommandContext(ctx, m.rclonePath, args...) //nolint:gosec // validated rclone binary with sanitized env
	configureResticCancel(cmd)
	cmd.Env = buildResticEnv(spec)

	stdoutBuf := newLimitedBuffer(maxStdoutBytes)
	cmd.Stdout = stdoutBuf

	stderrPipe, pipeErr := cmd.StderrPipe()
	if pipeErr != nil {
		return port.MirrorSyncResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, pipeErr, map[string]any{"detail": pipeErr.Error()})
	}

	if err := cmd.Start(); err != nil {
		return port.MirrorSyncResult{}, domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": err.Error()})
	}

	rawStderrBuf := newHeadTailBuffer(detailLogHeadBytes, detailLogTailBytes)
	detailBuf := domain.NewJSONLogBuffer(detailLogHeadBytes, detailLogTailBytes)
	var tracker rcloneMirrorStatsTracker
	var statsMu sync.Mutex

	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		stderrReader := io.TeeReader(stderrPipe, rawStderrBuf)
		_ = readBoundedLines(stderrReader, func(line []byte) {
			statsMu.Lock()
			progress, hasProgress := tracker.consumeLine(line)
			statsMu.Unlock()
			if normalized := domain.NormalizeJSONLLine(string(line), domain.LogSourceRclone, domain.LogLevelInfo, "stderr", op, time.Now().UTC()); normalized != "" {
				detailBuf.WriteLine(normalized)
			}
			if hasProgress && onProgress != nil {
				onProgress(progress)
			}
		})
		_, _ = io.Copy(io.Discard, stderrReader)
	}()

	<-scanDone
	waitErr := cmd.Wait()

	detailLog := detailBuf.String()
	if waitErr != nil {
		return port.MirrorSyncResult{
			DetailLog: detailLog,
		}, classifyResticErrorForRepo(spec.URI, op, ctx.Err(), extractExitCode(waitErr), rawStderrBuf.String(), waitErr)
	}

	statsMu.Lock()
	res := tracker.summarize(detailLog)
	statsMu.Unlock()
	return res, nil
}
