package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
)

// TOMLConfigStore persists AppConfig as TOML using atomic file replacement.
type TOMLConfigStore struct {
	path       string
	appVersion string
}

// NewTOMLConfigStore creates a TOMLConfigStore at the given file path.
func NewTOMLConfigStore(path, appVersion string) *TOMLConfigStore {
	return &TOMLConfigStore{
		path:       path,
		appVersion: appVersion,
	}
}

// ConfigPath returns the absolute or configured path to config.toml.
func (s *TOMLConfigStore) ConfigPath() string {
	return s.path
}

// Load reads config.toml, returning DefaultAppConfig if the file does not yet exist.
func (s *TOMLConfigStore) Load(ctx context.Context) (domain.AppConfig, error) {
	if err := ctx.Err(); err != nil {
		return domain.AppConfig{}, err
	}

	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return config.DefaultAppConfig(s.appVersion), nil
		}
		return domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}

	cfg := config.DefaultAppConfig(s.appVersion)
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
			"field":  "config.toml",
			"reason": err.Error(),
		})
	}
	if cfg.Version == 0 {
		cfg.Version = domain.CurrentConfigVersion
	}
	return cfg, nil
}

// Save writes cfg to config.toml atomically via a temp file in the same directory.
func (s *TOMLConfigStore) Save(ctx context.Context, cfg domain.AppConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if cfg.Version == 0 {
		cfg.Version = domain.CurrentConfigVersion
	}

	data, err := toml.Marshal(cfg)
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
			"field":  "config.toml",
			"reason": err.Error(),
		})
	}

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}

	tmp, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	if err := tmp.Close(); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": fmt.Sprintf("rename config: %v", err),
		})
	}
	return nil
}

// MarshalProfileTOML serializes a single profile (without secrets) for export or repo embedding.
func MarshalProfileTOML(p domain.Profile) ([]byte, error) {
	return toml.Marshal(p)
}

// UnmarshalProfileTOML deserializes an exported profile TOML document.
func UnmarshalProfileTOML(data []byte) (domain.Profile, error) {
	var p domain.Profile
	if err := toml.Unmarshal(data, &p); err != nil {
		return domain.Profile{}, domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
			"field":  "profile.toml",
			"reason": err.Error(),
		})
	}
	return p, nil
}
