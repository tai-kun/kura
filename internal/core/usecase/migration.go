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

// ProfileCodec encodes and decodes individual profiles without secrets (e.g. TOML).
type ProfileCodec interface {
	MarshalProfile(p domain.Profile) ([]byte, error)
	UnmarshalProfile(data []byte) (domain.Profile, error)
}

// MigrationUseCase handles profile export/import, path remapping, existing repo attachment, and recovery sheets.
type MigrationUseCase struct {
	configStore port.ConfigStore
	secrets     port.SecretStore
	registry    port.DestinationRegistry
	engine      port.SnapshotEngine
	scheduler   port.Scheduler
	codec       ProfileCodec
	binaryPath  string
}

// NewMigrationUseCase creates a MigrationUseCase.
func NewMigrationUseCase(
	configStore port.ConfigStore,
	secrets port.SecretStore,
	registry port.DestinationRegistry,
	engine port.SnapshotEngine,
	scheduler port.Scheduler,
	codec ProfileCodec,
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
		codec:       codec,
		binaryPath:  binaryPath,
	}
}

// ExportProfileTOML exports a profile configuration without any secrets.
func (u *MigrationUseCase) ExportProfileTOML(ctx context.Context, profileID string) (string, error) {
	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return "", err
	}
	profile, err := config.FindProfile(cfg, profileID)
	if err != nil {
		return "", err
	}
	raw, err := u.codec.MarshalProfile(profile)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// PreviewImportTOML parses an exported TOML profile and detects source paths missing on this machine.
func (u *MigrationUseCase) PreviewImportTOML(tomlText string) (domain.ImportPreview, error) {
	profile, err := u.codec.UnmarshalProfile([]byte(tomlText))
	if err != nil {
		return domain.ImportPreview{}, err
	}

	seen := make(map[string]struct{})
	var items []domain.PathRemapItem
	for _, t := range profile.Targets {
		for _, p := range t.Selection.Paths {
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			_, statErr := os.Stat(p)
			if statErr != nil {
				items = append(items, domain.PathRemapItem{
					OriginalPath: p,
					RemappedPath: p,
					Exists:       false,
				})
			}
		}
	}

	return domain.ImportPreview{
		Profile:      profile,
		MissingPaths: items,
	}, nil
}

// ImportProfileTOML imports a profile with optional cross-OS path remappings and syncs schedules.
func (u *MigrationUseCase) ImportProfileTOML(ctx context.Context, tomlText string, remaps map[string]string) (domain.Profile, error) {
	profile, err := u.codec.UnmarshalProfile([]byte(tomlText))
	if err != nil {
		return domain.Profile{}, err
	}

	for ti := range profile.Targets {
		for pi, orig := range profile.Targets[ti].Selection.Paths {
			if mapped, ok := remaps[orig]; ok && strings.TrimSpace(mapped) != "" {
				profile.Targets[ti].Selection.Paths[pi] = mapped
			}
		}
	}

	if err := config.ValidateProfile(profile, u.registry); err != nil {
		return domain.Profile{}, err
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.Profile{}, err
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
		return domain.Profile{}, err
	}
	if u.scheduler != nil {
		_ = u.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, u.binaryPath))
	}
	return profile, nil
}

// ConnectExistingRepo verifies credentials against an existing repository and attaches it in restore_only or read_write mode.
func (u *MigrationUseCase) ConnectExistingRepo(
	ctx context.Context,
	profileID, profileName string,
	target domain.TargetConfig,
	password string,
) (domain.Profile, error) {
	if target.Mode != domain.TargetModeRestoreOnly && target.Mode != domain.TargetModeReadWrite {
		target.Mode = domain.TargetModeRestoreOnly
	}
	if target.PasswordKeyringKey == "" {
		target.PasswordKeyringKey = fmt.Sprintf("kura:profile:%s:%s", profileID, target.ID)
	}

	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.Profile{}, domain.NewCodedError(domain.ErrCodeProviderNotFound, map[string]any{"type": target.Type})
	}
	if err := provider.ValidateOptions(target.Options); err != nil {
		return domain.Profile{}, err
	}

	if err := u.secrets.Set(ctx, target.PasswordKeyringKey, password); err != nil {
		return domain.Profile{}, err
	}

	spec, err := provider.ResolveRepo(ctx, target)
	if err != nil {
		return domain.Profile{}, err
	}

	passwordCmd := []string{u.binaryPath, "password-helper", "--key", target.PasswordKeyringKey}
	if _, err := u.engine.Snapshots(ctx, spec, passwordCmd, nil); err != nil {
		return domain.Profile{}, err
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.Profile{}, err
	}

	target.Primary = true
	target.Enabled = true
	profile := domain.Profile{
		ID:                profileID,
		Name:              profileName,
		Enabled:           true,
		EmbedConfigInRepo: target.Mode == domain.TargetModeReadWrite,
		Targets:           []domain.TargetConfig{target},
	}

	if err := config.ValidateProfile(profile, u.registry); err != nil {
		return domain.Profile{}, err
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
		return domain.Profile{}, err
	}
	if u.scheduler != nil {
		_ = u.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, u.binaryPath))
	}
	return profile, nil
}

// BuildRecoverySheet generates an app-independent recovery guide with standard restic/rclone commands.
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

	envPrefix := ""
	if rcloneCfg, ok := spec.Env["RCLONE_CONFIG"]; ok && rcloneCfg != "" {
		envPrefix = fmt.Sprintf("RCLONE_CONFIG=%q ", rcloneCfg)
	}

	commands := []string{
		fmt.Sprintf("%srestic -r %q snapshots", envPrefix, spec.URI),
		fmt.Sprintf("%srestic -r %q restore latest --target ./restored", envPrefix, spec.URI),
	}

	var b strings.Builder
	b.WriteString("# Kura App-Independent Recovery Sheet\n\n")
	fmt.Fprintf(&b, "- **Profile**: %s (`%s`)\n", profile.Name, profile.ID)
	fmt.Fprintf(&b, "- **Target**: `%s` (`%s`)\n", target.ID, target.Type)
	fmt.Fprintf(&b, "- **Repository URI**: `%s`\n", spec.URI)
	b.WriteString("- **Encryption Password**: `____________________________` (fill in manually; never stored in plaintext)\n\n")
	b.WriteString("## Standard Recovery Commands (Without Kura)\n\n```bash\n")
	for _, cmd := range commands {
		b.WriteString(cmd + "\n")
	}
	b.WriteString("```\n")

	return domain.RecoverySheet{
		ProfileID:   profile.ID,
		ProfileName: profile.Name,
		TargetID:    target.ID,
		TargetType:  target.Type,
		RepoURI:     spec.URI,
		Commands:    commands,
		Markdown:    b.String(),
	}, nil
}
