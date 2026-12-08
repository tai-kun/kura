package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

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
	Level string `json:"level"`
	Msg   string `json:"msg"`
	Stats *struct {
		Bytes      int64   `json:"bytes"`
		TotalBytes int64   `json:"totalBytes"`
		Speed      float64 `json:"speed"`
		Transfers  int64   `json:"transfers"`
	} `json:"stats"`
}

// SyncToRemote mirrors the local restic repository to the remote rclone destination via `rclone sync`.
func (m *RcloneMirror) SyncToRemote(
	ctx context.Context,
	req port.MirrorSyncRequest,
	onProgress func(domain.Progress),
) (port.MirrorSyncResult, error) {
	localRepo := strings.TrimSpace(req.LocalRepoPath)
	if localRepo == "" {
		return port.MirrorSyncResult{}, domain.InvalidField("local_repo_path", "local repository path is required")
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
		"--stats", "1s",
		"--stats-log-level", "INFO",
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
	if localRepo == "" {
		return port.MirrorSyncResult{}, domain.InvalidField("local_repo_path", "local repository path is required")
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
		"--stats", "1s",
		"--stats-log-level", "INFO",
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

	stderrBuf := newHeadTailBuffer(detailLogHeadBytes, detailLogTailBytes)
	var lastStats struct {
		bytes     int64
		transfers int64
	}
	var statsMu sync.Mutex

	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		reader := bufio.NewReaderSize(io.TeeReader(stderrPipe, stderrBuf), 64*1024)
		for {
			line, readErr := reader.ReadBytes('\n')
			if len(line) > 0 {
				var entry rcloneJSONLogEntry
				if jsonErr := json.Unmarshal(line, &entry); jsonErr == nil && entry.Stats != nil {
					statsMu.Lock()
					lastStats.bytes = entry.Stats.Bytes
					lastStats.transfers = entry.Stats.Transfers
					statsMu.Unlock()
					if onProgress != nil {
						pct := 0.0
						if entry.Stats.TotalBytes > 0 {
							pct = float64(entry.Stats.Bytes) / float64(entry.Stats.TotalBytes) * 100.0
							if pct > 100 {
								pct = 100
							}
						}
						onProgress(domain.Progress{
							Percent:    pct,
							BytesDone:  entry.Stats.Bytes,
							BytesTotal: entry.Stats.TotalBytes,
							SpeedBps:   int64(entry.Stats.Speed),
						})
					}
				}
			}
			if readErr != nil {
				break
			}
		}
	}()

	waitErr := cmd.Wait()
	<-scanDone

	stderrStr := stderrBuf.String()
	if waitErr != nil {
		return port.MirrorSyncResult{
			DetailLog: stderrStr,
		}, classifyResticErrorForRepo(spec.URI, op, ctx.Err(), extractExitCode(waitErr), stderrStr, waitErr)
	}

	statsMu.Lock()
	res := port.MirrorSyncResult{
		FilesTransferred: lastStats.transfers,
		BytesTransferred: lastStats.bytes,
		DetailLog:        stderrStr,
	}
	statsMu.Unlock()
	return res, nil
}
