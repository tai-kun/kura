package destination

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

var resticURISchemes = []string{
	"sftp:", "rclone:", "s3:", "rest:", "b2:", "gs:", "azure:", "swift:", "local:",
}

// LocalProvider implements DestinationProvider for local filesystem and removable drive targets.
type LocalProvider struct {
	mountChecker port.MountChecker
}

// NewLocalProvider creates a LocalProvider backed by the given MountChecker.
func NewLocalProvider(mountChecker port.MountChecker) *LocalProvider {
	return &LocalProvider{mountChecker: mountChecker}
}

func (p *LocalProvider) Type() string           { return "local" }
func (p *LocalProvider) DisplayNameKey() string { return "provider.local.name" }

func (p *LocalProvider) Capabilities() port.DestinationCapabilities {
	return port.DestinationCapabilities{
		SupportsMountGuard: true,
		SupportsOAuth:      false,
		SupportsBandwidth:  false,
		SupportsFUSE:       true,
	}
}

func (p *LocalProvider) ValidateOptions(opts map[string]any) error {
	rawRepoPath := strings.TrimSpace(stringOpt(opts, "repo_path"))
	if rawRepoPath == "" {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "options.repo_path",
			"reason": "repo_path is required for local destination",
		})
	}
	repoPath, err := domain.ExpandHomePath(rawRepoPath)
	if err != nil || hasControlChar(repoPath) || hasResticScheme(repoPath) || !filepath.IsAbs(repoPath) {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "options.repo_path",
			"reason": "repo_path must be an absolute local filesystem path without URI scheme",
		})
	}

	rawMountPoint := strings.TrimSpace(stringOpt(opts, "mount_point"))
	if rawMountPoint != "" {
		mountPoint, err := domain.ExpandHomePath(rawMountPoint)
		if err != nil || hasControlChar(mountPoint) || !filepath.IsAbs(mountPoint) || isRootMountPoint(mountPoint) {
			return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "options.mount_point",
				"reason": "mount_point must be a non-root absolute path",
			})
		}
		if !isPathWithin(mountPoint, repoPath) {
			return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "options.repo_path",
				"reason": "repo_path must be inside mount_point when mount_point is configured",
			})
		}
	}

	markerFile := strings.TrimSpace(stringOpt(opts, "marker_file"))
	if markerFile != "" {
		if hasControlChar(markerFile) || !filepath.IsLocal(markerFile) {
			return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "options.marker_file",
				"reason": "marker_file must be a relative path within mount_point",
			})
		}
	}
	return nil
}

func (p *LocalProvider) Preflight(ctx context.Context, target domain.TargetConfig) error {
	if err := p.ValidateOptions(target.Options); err != nil {
		return err
	}
	rawMountPoint := strings.TrimSpace(stringOpt(target.Options, "mount_point"))
	markerFile := strings.TrimSpace(stringOpt(target.Options, "marker_file"))
	if rawMountPoint == "" {
		return nil
	}
	mountPoint, err := domain.ExpandHomePath(rawMountPoint)
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{"field": "options.mount_point"})
	}
	// Fail-closed: if a mount_point guard is configured, never allow writes without an active MountChecker.
	if p.mountChecker == nil {
		return domain.NewCodedError(domain.ErrCodeTargetUnmounted, map[string]any{"mount_point": mountPoint})
	}
	return p.mountChecker.VerifyMounted(ctx, mountPoint, markerFile)
}

func (p *LocalProvider) ResolveRepo(_ context.Context, target domain.TargetConfig) (port.RepoSpec, error) {
	if err := p.ValidateOptions(target.Options); err != nil {
		return port.RepoSpec{}, err
	}
	expandedRepo, err := domain.ExpandHomePath(stringOpt(target.Options, "repo_path"))
	if err != nil {
		return port.RepoSpec{}, domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{"field": "options.repo_path"})
	}
	repoPath := filepath.Clean(expandedRepo)
	return port.RepoSpec{
		URI: repoPath,
		Env: map[string]string{},
	}, nil
}

func hasResticScheme(p string) bool {
	lower := strings.ToLower(p)
	for _, s := range resticURISchemes {
		if strings.HasPrefix(lower, s) {
			return true
		}
	}
	return false
}

func resolveExistingPrefix(p string) string {
	cleaned := filepath.Clean(p)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	cur := cleaned
	suffix := make([]string, 0)
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

func isPathWithin(parent, candidate string) bool {
	p := resolveExistingPrefix(parent)
	c := resolveExistingPrefix(candidate)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p = strings.ToLower(p)
		c = strings.ToLower(c)
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}

//declscope:shared // shared control-character validator across destination providers
func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

//declscope:shared // shared option extractor across destination providers
func stringOpt(opts map[string]any, key string) string {
	if opts == nil {
		return ""
	}
	v, ok := opts[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func isRootMountPoint(p string) bool {
	cleaned := filepath.Clean(p)
	if cleaned == string(filepath.Separator) || cleaned == "." || cleaned == ".." {
		return true
	}
	vol := filepath.VolumeName(cleaned)
	if vol != "" && (cleaned == vol || cleaned == vol+string(filepath.Separator)) {
		return true
	}
	return filepath.Dir(cleaned) == cleaned
}
