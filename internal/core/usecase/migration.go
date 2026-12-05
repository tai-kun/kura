package usecase

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

// MigrationUseCase handles profile export/import, path remapping, existing repo attachment, and recovery sheets.
type MigrationUseCase struct {
	configStore port.ConfigStore
	secrets     port.SecretStore
	registry    port.DestinationRegistry
	engine      port.SnapshotEngine
	scheduler   port.Scheduler
	binaryPath  string
}

// NewMigrationUseCase creates a MigrationUseCase.
func NewMigrationUseCase(
	configStore port.ConfigStore,
	secrets port.SecretStore,
	registry port.DestinationRegistry,
	engine port.SnapshotEngine,
	scheduler port.Scheduler,
	binaryPath string,
) *MigrationUseCase {
	if binaryPath == "" {
		binaryPath = "kura"
	}
	return &MigrationUseCase{
		configStore: configStore,
		secrets:     secrets,
		registry:    registry,
		engine:      engine,
		scheduler:   scheduler,
		binaryPath:  binaryPath,
	}
}

// PreviewImport inspects an imported profile and identifies source paths missing on this machine.
func (u *MigrationUseCase) PreviewImport(profile domain.Profile) domain.ImportPreview {
	var missing []domain.PathRemapItem
	seen := make(map[string]struct{})
	for _, t := range profile.Targets {
		for _, p := range t.Selection.Paths {
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			_, err := os.Stat(p)
			exists := err == nil
			if !exists {
				missing = append(missing, domain.PathRemapItem{
					OriginalPath: p,
					RemappedPath: p,
					Exists:       false,
				})
			}
		}
	}
	return domain.ImportPreview{
		Profile:      profile,
		MissingPaths: missing,
	}
}

// ApplyPathRemap rewrites source paths in a profile according to user-provided remappings.
func (u *MigrationUseCase) ApplyPathRemap(profile domain.Profile, remaps map[string]string) domain.Profile {
	if len(remaps) == 0 {
		return profile
	}
	for i := range profile.Targets {
		paths := profile.Targets[i].Selection.Paths
		for j, p := range paths {
			if next, ok := remaps[p]; ok && strings.TrimSpace(next) != "" {
				paths[j] = next
			}
		}
	}
	return profile
}

// ConnectExistingRepo validates credentials against an existing restic repository and attaches it as a profile.
func (u *MigrationUseCase) ConnectExistingRepo(
	ctx context.Context,
	profile domain.Profile,
	targetID string,
	password string,
) ([]domain.SnapshotInfo, error) {
	if err := config.ValidateProfile(profile, u.registry); err != nil {
		return nil, err
	}
	target, err := config.ResolveTarget(profile, targetID)
	if err != nil {
		return nil, err
	}
	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return nil, domain.NewCodedError(domain.ErrCodeProviderNotFound, map[string]any{"type": target.Type})
	}
	if err := u.secrets.Set(ctx, target.PasswordKeyringKey, password); err != nil {
		return nil, err
	}
	spec, err := provider.ResolveRepo(ctx, target)
	if err != nil {
		return nil, err
	}

	passwordCmd := []string{u.binaryPath, "password-helper", "--key", target.PasswordKeyringKey}
	snapshots, err := u.engine.Snapshots(ctx, spec, passwordCmd, nil)
	if err != nil {
		return nil, err
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return nil, err
	}
	replaced := false
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == profile.ID {
			cfg.Profiles[i] = profile
			replaced = true
			break
		}
	}
	if !replaced {
		cfg.Profiles = append(cfg.Profiles, profile)
	}
	if err := u.configStore.Save(ctx, cfg); err != nil {
		return nil, err
	}
	if u.scheduler != nil {
		_ = u.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, u.binaryPath))
	}
	return snapshots, nil
}

// BuildRecoverySheet generates standard restic/rclone commands to recover data without Kura.
func (u *MigrationUseCase) BuildRecoverySheet(ctx context.Context, profileID, targetID string) (domain.RecoverySheet, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.RecoverySheet{}, err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return domain.RecoverySheet{}, err
	}
	target, err := config.ResolveTarget(profile, targetID)
	if err != nil {
		return domain.RecoverySheet{}, err
	}
	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.RecoverySheet{}, domain.NewCodedError(domain.ErrCodeProviderNotFound, map[string]any{"type": target.Type})
	}
	spec, err := provider.ResolveRepo(ctx, target)
	if err != nil {
		return domain.RecoverySheet{}, err
	}

	commands := []string{
		fmt.Sprintf("export RESTIC_REPOSITORY=%q", spec.URI),
		`export RESTIC_PASSWORD="" # Enter your encryption password here`,
	}
	if rcloneCfg, ok := spec.Env["RCLONE_CONFIG"]; ok && rcloneCfg != "" {
		commands = append(commands, fmt.Sprintf("export RCLONE_CONFIG=%q", rcloneCfg))
	}
	commands = append(commands,
		fmt.Sprintf("restic snapshots --tag %q", "profile:"+profile.ID),
		"restic ls latest",
		"restic restore latest --target ./restored_files",
	)

	var md strings.Builder
	md.WriteString(fmt.Sprintf("# Kura App-Independent Recovery Sheet (%s / %s)\n\n", profile.Name, target.ID))
	md.WriteString(fmt.Sprintf("- **Profile ID**: `%s`\n", profile.ID))
	md.WriteString(fmt.Sprintf("- **Target**: `%s` (`%s`)\n", target.ID, target.Type))
	md.WriteString(fmt.Sprintf("- **Repository URI**: `%s`\n", spec.URI))
	md.WriteString("- **Encryption Password**: *(stored separately by user — never printed here)*\n\n")
	md.WriteString("```bash\n")
	for _, c := range commands {
		md.WriteString(c + "\n")
	}
	md.WriteString("```\n")

	return domain.RecoverySheet{
		ProfileID:   profile.ID,
		ProfileName: profile.Name,
		TargetID:    target.ID,
		TargetType:  target.Type,
		RepoURI:     spec.URI,
		Commands:    commands,
		Markdown:    md.String(),
	}, nil
}
