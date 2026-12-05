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
	if strings.TrimSpace(stringOpt(opts, "rclone_remote")) == "" {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "options.rclone_remote",
			"reason": "rclone_remote is required for gdrive destination",
		})
	}
	if strings.TrimSpace(stringOpt(opts, "repo_subpath")) == "" {
		return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "options.repo_subpath",
			"reason": "repo_subpath is required for gdrive destination",
		})
	}
	return nil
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
	remote := strings.TrimSuffix(strings.TrimSpace(stringOpt(target.Options, "rclone_remote")), ":")
	subpath := strings.TrimPrefix(strings.TrimSpace(stringOpt(target.Options, "repo_subpath")), "/")

	env := map[string]string{}
	if p.rcloneConfigPath != "" {
		env["RCLONE_CONFIG"] = p.rcloneConfigPath
	}

	return port.RepoSpec{
		URI: fmt.Sprintf("rclone:%s:%s", remote, subpath),
		Env: env,
	}, nil
}
