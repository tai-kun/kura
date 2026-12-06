//declscope:namespace tomlConfig

package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/tai-kun/kura/internal/core/config"
)

func setupBenchTOMLConfigStore(b *testing.B) *TOMLConfigStore {
	b.Helper()
	cfgPath := filepath.Join(b.TempDir(), "kura", "config.toml")
	st := NewTOMLConfigStore(cfgPath, "1.0.0")
	ctx := context.Background()
	cfg := config.DefaultAppConfig("1.0.0")
	for i := range 3 {
		p := config.NewLocalFirstProfile(
			fmt.Sprintf("profile-%d", i),
			fmt.Sprintf("Profile %d", i),
			[]string{fmt.Sprintf("/home/user/projects/%d", i), fmt.Sprintf("/home/user/docs/%d", i)},
			fmt.Sprintf("/mnt/backup/repo-%d", i),
			"/mnt/backup",
			".kura-target",
		)
		cfg.Profiles = append(cfg.Profiles, p)
	}
	if err := st.Save(ctx, cfg); err != nil {
		b.Fatalf("Save failed: %v", err)
	}
	return st
}

func BenchmarkTOMLConfigStoreLoad(b *testing.B) {
	ctx := context.Background()

	b.Run("Single", func(b *testing.B) {
		st := setupBenchTOMLConfigStore(b)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			cfg, err := st.Load(ctx)
			if err != nil {
				b.Fatalf("Load failed: %v", err)
			}
			if len(cfg.Profiles) != 3 {
				b.Fatalf("expected 3 profiles, got %d", len(cfg.Profiles))
			}
		}
	})

	b.Run("Parallel", func(b *testing.B) {
		st := setupBenchTOMLConfigStore(b)
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				cfg, err := st.Load(ctx)
				if err != nil {
					b.Errorf("Load failed: %v", err)
					return
				}
				if len(cfg.Profiles) != 3 {
					b.Errorf("expected 3 profiles, got %d", len(cfg.Profiles))
					return
				}
			}
		})
	})

	b.Run("Snapshot", func(b *testing.B) {
		st := setupBenchTOMLConfigStore(b)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			cfg, err := st.LoadSnapshot(ctx)
			if err != nil {
				b.Fatalf("LoadSnapshot failed: %v", err)
			}
			if len(cfg.Profiles) != 3 {
				b.Fatalf("expected 3 profiles, got %d", len(cfg.Profiles))
			}
		}
	})

	b.Run("SnapshotParallel", func(b *testing.B) {
		st := setupBenchTOMLConfigStore(b)
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				cfg, err := st.LoadSnapshot(ctx)
				if err != nil {
					b.Errorf("LoadSnapshot failed: %v", err)
					return
				}
				if len(cfg.Profiles) != 3 {
					b.Errorf("expected 3 profiles, got %d", len(cfg.Profiles))
					return
				}
			}
		})
	})
}
