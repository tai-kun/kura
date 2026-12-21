package usecase

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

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

// PreviewImportTOML parses and validates an exported TOML profile and detects source paths missing on this machine.
func (u *MigrationUseCase) PreviewImportTOML(tomlText string) (domain.ImportPreview, error) {
	profile, err := u.codec.UnmarshalProfile([]byte(tomlText))
	if err != nil {
		return domain.ImportPreview{}, err
	}
	if err := config.ValidateProfile(profile, nil); err != nil {
		return domain.ImportPreview{}, err
	}
	if err := verifyImportedKeyringKeys(profile); err != nil {
		return domain.ImportPreview{}, err
	}

	seen := make(map[string]struct{})
	items := []domain.PathRemapItem{}
	for _, t := range profile.Targets {
		for _, p := range t.Selection.Paths {
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			checkPath := p
			if expanded, expErr := domain.ExpandHomePath(p); expErr == nil {
				checkPath = expanded
			}
			_, statErr := os.Stat(checkPath)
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
		if strings.TrimSpace(profile.Targets[ti].PasswordKeyringKey) == "" {
			profile.Targets[ti].PasswordKeyringKey = fmt.Sprintf("kura:profile:%s:%s", profile.ID, profile.Targets[ti].ID)
		}
	}

	if err := verifyImportedKeyringKeys(profile); err != nil {
		return domain.Profile{}, err
	}
	if err := config.ValidateProfile(profile, u.registry); err != nil {
		return domain.Profile{}, err
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.Profile{}, err
	}

	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == profile.ID {
			return domain.Profile{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "profile.id",
				"reason": "profile with this ID already exists",
			})
		}
	}
	cfg.Profiles = append(cfg.Profiles, profile)

	if err := u.configStore.Save(ctx, cfg); err != nil {
		return domain.Profile{}, err
	}
	if u.scheduler != nil {
		_ = u.scheduler.Sync(ctx, config.BuildScheduleJobs(cfg, u.binaryPath))
	}
	return profile, nil
}

func verifyImportedKeyringKeys(profile domain.Profile) error {
	for _, t := range profile.Targets {
		if strings.TrimSpace(t.PasswordKeyringKey) == "" {
			continue
		}
		expected := fmt.Sprintf("kura:profile:%s:%s", profile.ID, t.ID)
		if t.PasswordKeyringKey != expected {
			return domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
				"field":  "target.password_keyring_key",
				"reason": "imported keyring key must match target namespace",
			})
		}
	}
	return nil
}

// ConnectExistingRepo verifies credentials against an existing repository and attaches it in restore_only or read_write mode.
func (u *MigrationUseCase) ConnectExistingRepo(
	ctx context.Context,
	profileID, profileName string,
	target domain.TargetConfig,
	password string,
) (domain.Profile, error) {
	if len(password) == 0 || len(password) > config.MaxPasswordLength {
		return domain.Profile{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "password",
			"reason": "password must be non-empty and within maximum length",
		})
	}
	if target.Mode != domain.TargetModeRestoreOnly && target.Mode != domain.TargetModeReadWrite {
		target.Mode = domain.TargetModeRestoreOnly
	}
	if target.PasswordKeyringKey == "" {
		target.PasswordKeyringKey = fmt.Sprintf("kura:profile:%s:%s", profileID, target.ID)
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

	if err := verifyImportedKeyringKeys(profile); err != nil {
		return domain.Profile{}, err
	}
	if err := config.ValidateProfile(profile, u.registry); err != nil {
		return domain.Profile{}, err
	}

	provider, ok := u.registry.Get(target.Type)
	if !ok {
		return domain.Profile{}, domain.NewCodedError(domain.ErrCodeProviderNotFound, map[string]any{"type": target.Type})
	}
	spec, err := provider.ResolveRepo(ctx, target)
	if err != nil {
		return domain.Profile{}, err
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return domain.Profile{}, err
	}
	prevSecret, prevErr := u.secrets.Get(ctx, target.PasswordKeyringKey)
	hadPrevSecret := prevErr == nil && prevSecret != ""
	if err := u.secrets.Set(ctx, target.PasswordKeyringKey, password); err != nil {
		return domain.Profile{}, err
	}
	rollbackSecret := func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if hadPrevSecret {
			_ = u.secrets.Set(rbCtx, target.PasswordKeyringKey, prevSecret)
			return
		}
		_ = u.secrets.Delete(rbCtx, target.PasswordKeyringKey)
	}

	verifySpec := spec
	verifyEnv := make(map[string]string, len(spec.Env)+1)
	for k, v := range spec.Env {
		verifyEnv[k] = v
	}
	verifyEnv["RESTIC_PASSWORD"] = password
	verifySpec.Env = verifyEnv
	if _, err := u.engine.Snapshots(ctx, verifySpec, nil, nil); err != nil {
		rollbackSecret()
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
		rollbackSecret()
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
		envPrefix = fmt.Sprintf("RCLONE_CONFIG=%s ", posixSingleQuote(rcloneCfg))
	}

	quotedURI := posixSingleQuote(spec.URI)
	commands := []string{
		fmt.Sprintf("%srestic -r %s snapshots", envPrefix, quotedURI),
		fmt.Sprintf("%srestic -r %s restore latest --target ./restored", envPrefix, quotedURI),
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

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
