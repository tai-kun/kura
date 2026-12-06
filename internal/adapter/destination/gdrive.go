package destination

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

// GDriveProvider implements DestinationProvider for Google Drive via an isolated rclone.conf.
type GDriveProvider struct {
	rcloneConfigPath string
}

// NewGDriveProvider creates a GDriveProvider isolated to the dedicated rcloneConfigPath.
func NewGDriveProvider(rcloneConfigPath string) *GDriveProvider {
	return &GDriveProvider{rcloneConfigPath: rcloneConfigPath}
}

func (p *GDriveProvider) Type() string           { return "gdrive" }
func (p *GDriveProvider) DisplayNameKey() string { return "provider.gdrive.name" }

func (p *GDriveProvider) Capabilities() port.DestinationCapabilities {
	return port.DestinationCapabilities{
		SupportsMountGuard: false,
		SupportsOAuth:      true,
		SupportsBandwidth:  true,
		SupportsFUSE:       true,
	}
}

func (p *GDriveProvider) ValidateOptions(opts map[string]any) error {
	if _, err := domain.ParseRcloneRemoteName(stringOpt(opts, "rclone_remote")); err != nil {
		return err
	}

	subpath := strings.TrimSpace(stringOpt(opts, "repo_subpath"))
	if subpath == "" {
		return domain.InvalidField("options.repo_subpath", "repo_subpath is required for gdrive destination")
	}
	if !isSafeRepoSubpath(subpath) {
		return domain.InvalidField("options.repo_subpath", "repo_subpath contains invalid path traversal or disallowed characters")
	}
	return nil
}

func isSafeRepoSubpath(subpath string) bool {
	if hasControlChar(subpath) || strings.HasPrefix(subpath, "-") || strings.ContainsAny(subpath, ":,\\") {
		return false
	}
	trimmed := strings.TrimPrefix(subpath, "/")
	if trimmed == "" {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	return true
}

func (p *GDriveProvider) Preflight(_ context.Context, target domain.TargetConfig) error {
	if err := p.ValidateOptions(target.Options); err != nil {
		return err
	}
	if p.rcloneConfigPath != "" {
		if _, err := os.Stat(p.rcloneConfigPath); err != nil {
			return domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
				"field":  "rclone.conf",
				"reason": "dedicated rclone configuration is not initialized; complete Google Drive OAuth first",
			})
		}
	}
	return nil
}

func (p *GDriveProvider) ResolveRepo(_ context.Context, target domain.TargetConfig) (port.RepoSpec, error) {
	if err := p.ValidateOptions(target.Options); err != nil {
		return port.RepoSpec{}, err
	}
	remote, err := domain.ParseRcloneRemoteName(stringOpt(target.Options, "rclone_remote"))
	if err != nil {
		return port.RepoSpec{}, err
	}
	subpath := strings.TrimPrefix(strings.TrimSpace(stringOpt(target.Options, "repo_subpath")), "/")

	env := map[string]string{}
	if p.rcloneConfigPath != "" {
		env["RCLONE_CONFIG"] = p.rcloneConfigPath
	}

	return port.RepoSpec{
		URI: fmt.Sprintf("rclone:%s:%s", remote.String(), subpath),
		Env: env,
	}, nil
}
