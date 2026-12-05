package destination

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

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
	repoPath := stringOpt(opts, "repo_path")
	if strings.TrimSpace(repoPath) == "" {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "options.repo_path",
			"reason": "repo_path is required for local destination",
		})
	}
	return nil
}

func (p *LocalProvider) Preflight(ctx context.Context, target domain.TargetConfig) error {
	mountPoint := stringOpt(target.Options, "mount_point")
	markerFile := stringOpt(target.Options, "marker_file")
	if strings.TrimSpace(mountPoint) == "" {
		return nil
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
	repoPath := filepath.Clean(stringOpt(target.Options, "repo_path"))
	return port.RepoSpec{
		URI: repoPath,
		Env: map[string]string{},
	}, nil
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
