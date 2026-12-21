package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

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

	defaultStatTTL = 50 * time.Millisecond
)

type configCloneMeta struct {
	totalTargets     int
	totalBools       int
	totalStrings     int
	hasNestedOptions bool
}

type configCacheEntry struct {
	modTime   time.Time
	size      int64
	checkedAt int64
	cfg       domain.AppConfig
	meta      configCloneMeta
}

// TOMLConfigStore persists AppConfig as TOML using atomic file replacement.
type TOMLConfigStore struct {
	mu         sync.Mutex
	path       string
	appVersion string
	statTTL    atomic.Int64
	cache      atomic.Pointer[configCacheEntry]
}

// NewTOMLConfigStore creates a TOMLConfigStore at the given file path.
func NewTOMLConfigStore(path, appVersion string) *TOMLConfigStore {
	s := &TOMLConfigStore{
		path:       path,
		appVersion: appVersion,
	}
	s.statTTL.Store(int64(defaultStatTTL))
	return s
}

// SetStatTTL configures the minimum interval between os.Stat revalidations on cached loads.
func (s *TOMLConfigStore) SetStatTTL(ttl time.Duration) {
	if ttl < 0 {
		ttl = 0
	}
	s.statTTL.Store(int64(ttl))
}

// InvalidateCache clears the in-memory cached configuration so the next load re-reads disk.
func (s *TOMLConfigStore) InvalidateCache() {
	s.cache.Store(nil)
}

// ConfigPath returns the absolute or configured path to config.toml.
func (s *TOMLConfigStore) ConfigPath() string {
	return s.path
}

// Load reads config.toml, returning an isolated copy or DefaultAppConfig if the file does not exist.
func (s *TOMLConfigStore) Load(ctx context.Context) (domain.AppConfig, error) {
	entry, cfg, err := s.loadEntry(ctx)
	if err != nil {
		return domain.AppConfig{}, err
	}
	if entry != nil {
		return cloneAppConfigWithMeta(entry.cfg, entry.meta), nil
	}
	return cfg, nil
}

// LoadSnapshot returns a read-only snapshot of the cached configuration without cloning.
// Callers must not mutate slices or maps inside the returned AppConfig.
func (s *TOMLConfigStore) LoadSnapshot(ctx context.Context) (domain.AppConfig, error) {
	entry, cfg, err := s.loadEntry(ctx)
	if err != nil {
		return domain.AppConfig{}, err
	}
	if entry != nil {
		return entry.cfg, nil
	}
	return cfg, nil
}

func (s *TOMLConfigStore) loadEntry(ctx context.Context) (*configCacheEntry, domain.AppConfig, error) {
	if err := ctx.Err(); err != nil {
		return nil, domain.AppConfig{}, err
	}

	ttl := s.statTTL.Load()
	if entry := s.cache.Load(); entry != nil {
		if ttl > 0 && time.Now().UnixNano()-entry.checkedAt < ttl {
			return entry, domain.AppConfig{}, nil
		}
		if info, err := os.Stat(s.path); err == nil &&
			info.Size() == entry.size &&
			info.ModTime().Equal(entry.modTime) {
			if ttl > 0 {
				refreshed := *entry
				refreshed.checkedAt = time.Now().UnixNano()
				s.cache.Store(&refreshed)
				return &refreshed, domain.AppConfig{}, nil
			}
			return entry, domain.AppConfig{}, nil
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if entry := s.cache.Load(); entry != nil {
		if ttl > 0 && time.Now().UnixNano()-entry.checkedAt < ttl {
			return entry, domain.AppConfig{}, nil
		}
		if info, err := os.Stat(s.path); err == nil &&
			info.Size() == entry.size &&
			info.ModTime().Equal(entry.modTime) {
			if ttl > 0 {
				refreshed := *entry
				refreshed.checkedAt = time.Now().UnixNano()
				s.cache.Store(&refreshed)
				return &refreshed, domain.AppConfig{}, nil
			}
			return entry, domain.AppConfig{}, nil
		}
	}

	f, err := os.Open(s.path)
	if err != nil {
		s.cache.Store(nil)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, config.DefaultAppConfig(s.appVersion), nil
		}
		return nil, domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	defer func() { _ = f.Close() }()

	info, statErr := f.Stat()
	raw, err := io.ReadAll(io.LimitReader(f, MaxConfigTOMLBytes+1))
	if err != nil {
		return nil, domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": err.Error(),
		})
	}
	if len(raw) > MaxConfigTOMLBytes {
		return nil, domain.AppConfig{}, domain.NewCodedError(domain.ErrCodeInvalidConfig, map[string]any{
			"field":  "config.toml",
			"reason": fmt.Sprintf("config file exceeds maximum size of %d bytes", MaxConfigTOMLBytes),
		})
	}
	if err := checkTOMLNestingDepth(raw, MaxTOMLNestingDepth); err != nil {
		return nil, domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
			"field":  "config.toml",
			"reason": err.Error(),
		})
	}

	cfg := config.DefaultAppConfig(s.appVersion)
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return nil, domain.AppConfig{}, domain.WrapCodedError(domain.ErrCodeInvalidConfig, err, map[string]any{
			"field":  "config.toml",
			"reason": err.Error(),
		})
	}
	if cfg.Version == 0 {
		cfg.Version = domain.CurrentConfigVersion
	}
	for i := range cfg.Profiles {
		for j := range cfg.Profiles[i].Targets {
			cfg.Profiles[i].Targets[j].Recovery.NormalizeUploadLimit()
		}
	}

	if statErr == nil && info != nil {
		entry := &configCacheEntry{
			modTime:   info.ModTime(),
			size:      info.Size(),
			checkedAt: time.Now().UnixNano(),
			cfg:       cfg,
			meta:      computeCloneMeta(cfg),
		}
		s.cache.Store(entry)
		return entry, domain.AppConfig{}, nil
	}
	s.cache.Store(nil)
	return nil, cfg, nil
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
	if info, err := os.Lstat(s.path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return domain.NewCodedError(domain.ErrCodeIO, map[string]any{
			"detail": "refusing to overwrite symlink config file",
		})
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return domain.WrapCodedError(domain.ErrCodeIO, err, map[string]any{
			"detail": fmt.Sprintf("rename config: %v", err),
		})
	}
	syncParentDir(dir)

	if info, err := os.Stat(s.path); err == nil {
		meta := computeCloneMeta(cfg)
		s.cache.Store(&configCacheEntry{
			modTime:   info.ModTime(),
			size:      info.Size(),
			checkedAt: time.Now().UnixNano(),
			cfg:       cloneAppConfigWithMeta(cfg, meta),
			meta:      meta,
		})
	} else {
		s.cache.Store(nil)
	}
	return nil
}

func computeCloneMeta(src domain.AppConfig) configCloneMeta {
	var meta configCloneMeta
	for i := range src.Profiles {
		targets := src.Profiles[i].Targets
		meta.totalTargets += len(targets)
		for j := range targets {
			t := &targets[j]
			if t.InheritSelection != nil {
				meta.totalBools++
			}
			if t.InheritRetention != nil {
				meta.totalBools++
			}
			meta.totalStrings += len(t.Selection.Paths) + len(t.Selection.Include) + len(t.Selection.Exclude)
			if !meta.hasNestedOptions {
				for _, v := range t.Options {
					switch v.(type) {
					case map[string]any, []any, []string:
						meta.hasNestedOptions = true
					}
				}
			}
		}
	}
	return meta
}

func cloneAppConfigWithMeta(src domain.AppConfig, meta configCloneMeta) domain.AppConfig {
	dst := src
	if src.Profiles == nil {
		return dst
	}

	dst.Profiles = make([]domain.Profile, len(src.Profiles))
	targetSlab := make([]domain.TargetConfig, meta.totalTargets)
	boolSlab := make([]bool, meta.totalBools)
	strSlab := make([]string, meta.totalStrings)

	tOff, bOff, sOff := 0, 0, 0
	for i := range src.Profiles {
		p := src.Profiles[i]
		if p.Targets != nil {
			n := len(p.Targets)
			dstTargets := targetSlab[tOff : tOff+n : tOff+n]
			tOff += n
			for j := range p.Targets {
				t := p.Targets[j]
				if t.InheritSelection != nil {
					boolSlab[bOff] = *t.InheritSelection
					t.InheritSelection = &boolSlab[bOff]
					bOff++
				}
				if t.InheritRetention != nil {
					boolSlab[bOff] = *t.InheritRetention
					t.InheritRetention = &boolSlab[bOff]
					bOff++
				}
				if t.Options != nil {
					if !meta.hasNestedOptions {
						t.Options = maps.Clone(t.Options)
					} else {
						opts := make(map[string]any, len(t.Options))
						for k, v := range t.Options {
							opts[k] = cloneAny(v)
						}
						t.Options = opts
					}
				}
				t.Selection.Paths, sOff = copyStringSlab(strSlab, sOff, t.Selection.Paths)
				t.Selection.Include, sOff = copyStringSlab(strSlab, sOff, t.Selection.Include)
				t.Selection.Exclude, sOff = copyStringSlab(strSlab, sOff, t.Selection.Exclude)
				dstTargets[j] = t
			}
			p.Targets = dstTargets
		}
		dst.Profiles[i] = p
	}
	return dst
}

func copyStringSlab(slab []string, off int, src []string) ([]string, int) {
	if src == nil {
		return nil, off
	}
	n := len(src)
	if n == 0 {
		return []string{}, off
	}
	dst := slab[off : off+n : off+n]
	copy(dst, src)
	return dst, off + n
}

func cloneAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = cloneAny(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = cloneAny(val)
		}
		return out
	case []string:
		return slices.Clone(x)
	default:
		return v
	}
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
			if b == '"' {
				quotes := 1
				for quotes < 5 && i+quotes < len(data) && data[i+quotes] == '"' {
					quotes++
				}
				if quotes >= 3 {
					inMultiBasic = false
				}
				i += quotes - 1
			}
			continue
		}
		if inMultiLiteral {
			if b == '\'' {
				quotes := 1
				for quotes < 5 && i+quotes < len(data) && data[i+quotes] == '\'' {
					quotes++
				}
				if quotes >= 3 {
					inMultiLiteral = false
				}
				i += quotes - 1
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
