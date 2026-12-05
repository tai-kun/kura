package config

import (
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
	if len(jobs) != 3 {
		t.Fatalf("expected 3 scheduled jobs for gdrive-only profile, got %d", len(jobs))
	}
}
