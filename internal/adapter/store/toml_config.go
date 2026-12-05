package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/pelletier/go-toml/v2"

	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
)

const (
	// MaxConfigTOMLBytes caps config.toml reads to prevent OOM and parser stack exhaustion.
	MaxConfigTOMLBytes = 1024 * 1024
	// MaxProfileTOMLBytes caps imported profile.toml documents to 256 KiB.
	MaxProfileTOMLBytes = 256 * 1024
	// MaxTOMLNestingDepth caps bracket/brace nesting depth before invoking the TOML parser.
	MaxTOMLNestingDepth = 32
)

// TOMLConfigStore persists AppConfig as TOML using atomic file replacement.
type TOMLConfigStore struct {
	mu         sync.Mutex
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

	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := os.Open(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return config.DefaultAppConfig(s.appVersion), nil
		}
		return domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	defer func() { _ = f.Close() }()

	raw, err := io.ReadAll(io.LimitReader(f, MaxConfigTOMLBytes+1))
	if err != nil {
		return domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	if len(raw) > MaxConfigTOMLBytes {
		return domain.AppConfig{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "config.toml",
			"reason": fmt.Sprintf("config file exceeds maximum size of %d bytes", MaxConfigTOMLBytes),
		})
	}
	if err := checkTOMLNestingDepth(raw, MaxTOMLNestingDepth); err != nil {
		return domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
			"field":  "config.toml",
			"reason": err.Error(),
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

	s.mu.Lock()
	defer s.mu.Unlock()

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
	syncParentDir(dir)
	return nil
}

func syncParentDir(dir string) {
	d, err := os.Open(dir) //nolint:gosec // parent directory of app-managed config.toml for fsync
	if err != nil {
		return
	}
	defer func() { _ = d.Close() }()
	_ = d.Sync()
}

// MarshalProfileTOML serializes a single profile (without secrets) for export or repo embedding.
func MarshalProfileTOML(p domain.Profile) ([]byte, error) {
	return toml.Marshal(p)
}

// UnmarshalProfileTOML deserializes an exported profile TOML document with size and nesting guards.
func UnmarshalProfileTOML(data []byte) (domain.Profile, error) {
	if len(data) > MaxProfileTOMLBytes {
		return domain.Profile{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "profile.toml",
			"reason": fmt.Sprintf("profile TOML exceeds maximum size of %d bytes", MaxProfileTOMLBytes),
		})
	}
	if err := checkTOMLNestingDepth(data, MaxTOMLNestingDepth); err != nil {
		return domain.Profile{}, domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
			"field":  "profile.toml",
			"reason": err.Error(),
		})
	}
	var p domain.Profile
	if err := toml.Unmarshal(data, &p); err != nil {
		return domain.Profile{}, domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
			"field":  "profile.toml",
			"reason": err.Error(),
		})
	}
	return p, nil
}

func checkTOMLNestingDepth(data []byte, maxDepth int) error {
	depth := 0
	inBasic := false
	inLiteral := false
	inMultiBasic := false
	inMultiLiteral := false
	inComment := false
	escaped := false

	for i := 0; i < len(data); i++ {
		b := data[i]
		if inComment {
			if b == '\n' {
				inComment = false
			}
			continue
		}
		if inMultiBasic {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' && i+2 < len(data) && data[i+1] == '"' && data[i+2] == '"' {
				inMultiBasic = false
				i += 2
			}
			continue
		}
		if inMultiLiteral {
			if b == '\'' && i+2 < len(data) && data[i+1] == '\'' && data[i+2] == '\'' {
				inMultiLiteral = false
				i += 2
			}
			continue
		}
		if inBasic {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' || b == '\n' {
				inBasic = false
			}
			continue
		}
		if inLiteral {
			if b == '\'' || b == '\n' {
				inLiteral = false
			}
			continue
		}
		switch b {
		case '#':
			inComment = true
		case '"':
			if i+2 < len(data) && data[i+1] == '"' && data[i+2] == '"' {
				inMultiBasic = true
				i += 2
			} else {
				inBasic = true
			}
		case '\'':
			if i+2 < len(data) && data[i+1] == '\'' && data[i+2] == '\'' {
				inMultiLiteral = true
				i += 2
			} else {
				inLiteral = true
			}
		case '[', '{':
			depth++
			if depth > maxDepth {
				return fmt.Errorf("TOML nesting depth exceeds maximum of %d", maxDepth)
			}
		case ']', '}':
			if depth > 0 {
				depth--
			}
		}
	}
	return nil
}
