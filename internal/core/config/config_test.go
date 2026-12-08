package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestResolveTargetInheritsPrimarySelectionAndRetention(t *testing.T) {
	// Arrange
	profile := NewLocalFirstProfile("work", "Work", []string{"/home/user/projects"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	gdrive := NewOptionalGDriveTarget("work", "kura-gdrive", "KuraBackups/work")
	gdrive.Enabled = true
	profile.Targets = append(profile.Targets, gdrive)

	// Act
	resolved, err := ResolveTarget(profile, "gdrive")

	// Assert
	if err != nil {
		t.Fatalf("ResolveTarget returned error: %v", err)
	}
	if len(resolved.Selection.Paths) != 1 || resolved.Selection.Paths[0] != "/home/user/projects" {
		t.Fatalf("expected inherited paths, got %v", resolved.Selection.Paths)
	}
	if resolved.Retention.KeepDaily != 14 {
		t.Fatalf("expected inherited KeepDaily=14, got %d", resolved.Retention.KeepDaily)
	}
}

func TestDetachInheritanceCopiesCurrentPrimaryValues(t *testing.T) {
	// Arrange
	profile := NewLocalFirstProfile("work", "Work", []string{"/data/a", "/data/b"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	gdrive := NewOptionalGDriveTarget("work", "kura-gdrive", "KuraBackups/work")
	profile.Targets = append(profile.Targets, gdrive)

	// Act
	if err := DetachInheritance(&profile, "gdrive", true, false); err != nil {
		t.Fatalf("DetachInheritance failed: %v", err)
	}
	profile.Targets[0].Selection.Paths = []string{"/data/changed"}
	resolved, err := ResolveTarget(profile, "gdrive")

	// Assert
	if err != nil {
		t.Fatalf("ResolveTarget failed: %v", err)
	}
	if len(resolved.Selection.Paths) != 2 || resolved.Selection.Paths[0] != "/data/a" {
		t.Fatalf("expected snapshotted paths unaffected by primary change, got %v", resolved.Selection.Paths)
	}
	if resolved.Retention.KeepDaily != 14 {
		t.Fatalf("expected retention still inherited, got %d", resolved.Retention.KeepDaily)
	}
}

func TestValidateConfigEnforcesMinKeepGuard(t *testing.T) {
	// Arrange
	cfg := DefaultAppConfig("0.1.0")
	p := NewLocalFirstProfile("work", "Work", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	p.Targets[0].Retention.MinKeepGuard = 0
	cfg.Profiles = append(cfg.Profiles, p)

	// Act
	err := ValidateConfig(cfg, nil)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeMinKeepGuard {
		t.Fatalf("expected %s, got %v", domain.ErrCodeMinKeepGuard, err)
	}
}

func TestEnsureWritableAndBuildScheduleJobsBlockRestoreOnly(t *testing.T) {
	// Arrange
	cfg := DefaultAppConfig("0.1.0")
	p := NewLocalFirstProfile("work", "Work", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	p.Targets[0].Mode = domain.TargetModeRestoreOnly
	cfg.Profiles = append(cfg.Profiles, p)

	// Act
	writeErr := EnsureWritable(p.Targets[0])
	jobs := BuildScheduleJobs(cfg, "/usr/bin/kura")

	// Assert
	if domain.ErrorCode(writeErr) != domain.ErrCodeTargetRestoreOnly {
		t.Fatalf("expected %s, got %v", domain.ErrCodeTargetRestoreOnly, writeErr)
	}
	if len(jobs) != 0 {
		t.Fatalf("expected 0 scheduled jobs for restore_only target, got %d", len(jobs))
	}
}

func TestBuildScheduleJobsGeneratesBackupPruneCheckForReadWrite(t *testing.T) {
	// Arrange
	cfg := DefaultAppConfig("0.1.0")
	p := NewLocalFirstProfile("work", "Work", []string{"/tmp"}, "/mnt/hdd/repo", "/mnt/hdd", ".kura-target")
	cfg.Profiles = append(cfg.Profiles, p)

	// Act
	jobs := BuildScheduleJobs(cfg, "/usr/local/bin/kura")

	// Assert
	if len(jobs) != 3 {
		t.Fatalf("expected 3 scheduled jobs (backup, prune, check), got %d", len(jobs))
	}
	for _, j := range jobs {
		if !j.Persistent {
			t.Fatalf("expected persistent job for %s", j.ID)
		}
	}
}

func TestValidateProfileRejectsDestinationInsideSource(t *testing.T) {
	// Arrange
	cases := []struct {
		name     string
		source   string
		repoPath string
	}{
		{name: "same folder", source: "/home/user/Documents", repoPath: "/home/user/Documents"},
		{name: "subfolder of source", source: "/home/user/Documents", repoPath: "/home/user/Documents/kura-backup"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := domain.Profile{
				ID:      "docs",
				Name:    "Documents",
				Enabled: true,
				Targets: []domain.TargetConfig{
					{
						ID:      "local",
						Type:    "local",
						Primary: true,
						Mode:    domain.TargetModeReadWrite,
						Enabled: true,
						Options: map[string]any{"repo_path": tc.repoPath},
						Selection: domain.SelectionConfig{
							Paths: []string{tc.source},
						},
						Retention: domain.RetentionConfig{
							KeepLast:     5,
							MinKeepGuard: 1,
						},
					},
				},
			}

			// Act
			err := ValidateProfile(p, nil)

			// Assert
			if err == nil {
				t.Fatalf("expected validation error when destination %q is inside source %q", tc.repoPath, tc.source)
			}
			if domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
				t.Fatalf("expected ErrCodeConfigInvalid, got %v", err)
			}
		})
	}
}

func TestValidateProfileAllowsGDriveOnlyWithoutLocal(t *testing.T) {
	// Arrange
	p := NewGDriveProfile("cloud-only", "Cloud Only", []string{"/home/user/Documents"}, "kura-gdrive", "KuraBackups/cloud-only")

	// Act
	err := ValidateProfile(p, nil)
	invErr := domain.CheckProfileInvariants(p)
	jobs := BuildScheduleJobs(domain.AppConfig{Profiles: []domain.Profile{p}}, "/usr/bin/kura")

	// Assert
	if err != nil {
		t.Fatalf("expected gdrive-only profile to validate, got %v", err)
	}
	if invErr != nil {
		t.Fatalf("expected gdrive-only profile to satisfy invariants, got %v", invErr)
	}
	if len(jobs) != 1 {
		t.Fatalf("expected 1 scheduled sync job for gdrive-only profile, got %d", len(jobs))
	}
}

func TestValidateProfileEnforcesInputLimits(t *testing.T) {
	t.Run("rejects too many selection paths", func(t *testing.T) {
		paths := make([]string, MaxSelectionPaths+1)
		for i := range paths {
			paths[i] = fmt.Sprintf("/home/user/dir-%d", i)
		}
		p := NewGDriveProfile("many-paths", "Many Paths", paths, "kura-gdrive", "KuraBackups/many")
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config error for >%d paths, got %v", MaxSelectionPaths, err)
		}
	})

	t.Run("rejects too many exclude patterns", func(t *testing.T) {
		p := NewGDriveProfile("many-excludes", "Many Excludes", []string{"/home/user/Docs"}, "kura-gdrive", "KuraBackups/many")
		excludes := make([]string, MaxExcludePatterns+1)
		for i := range excludes {
			excludes[i] = fmt.Sprintf("**/*.tmp-%d", i)
		}
		p.Targets[0].Selection.Exclude = excludes
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config error for >%d excludes, got %v", MaxExcludePatterns, err)
		}
	})

	t.Run("rejects overly long profile name", func(t *testing.T) {
		longName := strings.Repeat("あ", MaxProfileNameLen+1)
		p := NewGDriveProfile("long-name", longName, []string{"/home/user/Docs"}, "kura-gdrive", "KuraBackups/long")
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config error for long name, got %v", err)
		}
	})

	t.Run("allows maximum valid counts cleanly", func(t *testing.T) {
		paths := make([]string, MaxSelectionPaths)
		for i := range paths {
			paths[i] = fmt.Sprintf("/home/user/dir-%d", i)
		}
		excludes := make([]string, MaxExcludePatterns)
		for i := range excludes {
			excludes[i] = fmt.Sprintf("**/*.tmp-%d", i)
		}
		p := NewGDriveProfile("max-valid", strings.Repeat("あ", MaxProfileNameLen), paths, "kura-gdrive", "KuraBackups/max")
		p.Targets[0].Selection.Exclude = excludes
		if err := ValidateProfile(p, nil); err != nil {
			t.Fatalf("expected max valid profile to pass, got %v", err)
		}
	})
}

func TestValidateConfig_SecurityHardening(t *testing.T) {
	t.Run("rejects invalid keyring key", func(t *testing.T) {
		p := NewLocalFirstProfile("work", "Work", []string{"/home/u/docs"}, "/mnt/usb/repo", "/mnt/usb", "")
		p.Targets[0].PasswordKeyringKey = "evil$(whoami)"
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config for bad keyring key, got %v", err)
		}
	})

	t.Run("rejects newline in schedules", func(t *testing.T) {
		p := NewLocalFirstProfile("work", "Work", []string{"/home/u/docs"}, "/mnt/usb/repo", "/mnt/usb", "")
		p.Targets[0].Schedule = "hourly\n[Service]\nExecStart=/bin/sh"
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config for newline in schedule, got %v", err)
		}
	})

	t.Run("rejects NUL byte in selection path", func(t *testing.T) {
		p := NewLocalFirstProfile("work", "Work", []string{"/home/u/a\x00b"}, "/mnt/usb/repo", "/mnt/usb", "")
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config for NUL in selection path, got %v", err)
		}
	})

	t.Run("rejects relative custom binary path", func(t *testing.T) {
		cfg := DefaultAppConfig("0.1.0")
		cfg.Binaries.ResticPath = "./evil-restic"
		if err := ValidateConfig(cfg, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config for relative binary path, got %v", err)
		}
	})
}

func TestValidateProfile_DetectsCircularBackupWithTildePath(t *testing.T) {
	// Arrange
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	p := NewLocalFirstProfile(
		"tilde-loop",
		"Tilde Loop",
		[]string{"~/Documents"},
		filepath.Join(fakeHome, "Documents", "backup"),
		"",
		"",
	)

	// Act
	err := ValidateProfile(p, nil)

	// Assert
	if domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected circular backup rejection with tilde source, got %v", err)
	}
}

func TestGDriveDefaultsUse10MbpsUploadLimit(t *testing.T) {
	// Arrange & Act
	profile := NewGDriveProfile("cloud", "Cloud", []string{"/home/user/Docs"}, "kura-gdrive", "KuraBackups/cloud")
	optional := NewOptionalGDriveTarget("work", "kura-gdrive", "KuraBackups/work")

	// Assert
	for _, tc := range []struct {
		name string
		rec  domain.RecoveryConfig
	}{
		{name: "NewGDriveProfile", rec: profile.Targets[0].Recovery},
		{name: "NewOptionalGDriveTarget", rec: optional.Recovery},
	} {
		if tc.rec.UploadLimitValue != DefaultGDriveUploadLimitValue ||
			tc.rec.UploadLimitUnit != DefaultGDriveUploadLimitUnit ||
			tc.rec.UploadLimitKiB != DefaultGDriveUploadLimitKiB {
			t.Fatalf("%s expected 10 Mbps (1220 KiB/s), got value=%d unit=%q kib=%d",
				tc.name, tc.rec.UploadLimitValue, tc.rec.UploadLimitUnit, tc.rec.UploadLimitKiB)
		}
	}
}

func TestValidateAndResolvePreserveExplicitUnlimitedUploadLimit(t *testing.T) {
	// Arrange
	profile := NewGDriveProfile("cloud", "Cloud", []string{"/home/user/Docs"}, "kura-gdrive", "KuraBackups/cloud")
	profile.Targets[0].Recovery.UploadLimitValue = 0
	profile.Targets[0].Recovery.UploadLimitUnit = domain.UploadLimitUnitMbps
	profile.Targets[0].Recovery.UploadLimitKiB = 0

	// Act
	err := ValidateProfile(profile, nil)
	resolved, resolveErr := ResolveTarget(profile, "gdrive")

	// Assert
	if err != nil {
		t.Fatalf("expected explicit unlimited profile to validate, got %v", err)
	}
	if resolveErr != nil {
		t.Fatalf("ResolveTarget failed: %v", resolveErr)
	}
	if resolved.Recovery.UploadLimitKiB != 0 || resolved.Recovery.UploadLimitValue != 0 {
		t.Fatalf("expected explicit unlimited 0 to be preserved, got %+v", resolved.Recovery)
	}
}

func TestValidateProfileRejectsInvalidUploadLimitAndOutOfRangeSchedule(t *testing.T) {
	t.Run("rejects out-of-range schedule time", func(t *testing.T) {
		p := NewLocalFirstProfile("work", "Work", []string{"/home/u/docs"}, "/mnt/usb/repo", "/mnt/usb", "")
		p.Targets[0].Schedule = "daily 25:00"
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config for out-of-range schedule, got %v", err)
		}
	})

	t.Run("rejects invalid upload limit unit", func(t *testing.T) {
		p := NewGDriveProfile("cloud", "Cloud", []string{"/home/u/docs"}, "kura-gdrive", "KuraBackups/cloud")
		p.Targets[0].Recovery.UploadLimitUnit = domain.UploadLimitUnit("GBps")
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config for invalid upload limit unit, got %v", err)
		}
	})

	t.Run("rejects upload limit exceeding max KiB", func(t *testing.T) {
		p := NewGDriveProfile("cloud", "Cloud", []string{"/home/u/docs"}, "kura-gdrive", "KuraBackups/cloud")
		p.Targets[0].Recovery.UploadLimitKiB = domain.MaxUploadLimitKiB + 1
		if err := ValidateProfile(p, nil); domain.ErrorCode(err) != domain.ErrCodeInvalidConfig {
			t.Fatalf("expected invalid config for excessive upload_limit_kib, got %v", err)
		}
	})
}
