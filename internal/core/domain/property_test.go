//declscope:namespace validated

package domain

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/quick"
	"time"
)

func genCandidateIdentifier(rng *rand.Rand) string {
	switch rng.IntN(6) {
	case 0, 1, 2:
		const alpha = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"
		n := rng.IntN(20) + 1
		var b strings.Builder
		b.WriteByte(alpha[rng.IntN(62)])
		for i := 1; i < n; i++ {
			ch := alpha[rng.IntN(len(alpha))]
			if ch == '.' && b.Len() > 0 && b.String()[b.Len()-1] == '.' {
				ch = '_'
			}
			b.WriteByte(ch)
		}
		return b.String()
	case 3:
		return "bad..id"
	case 4:
		return "../etc/passwd"
	default:
		return "-leading-dash\n"
	}
}

func TestProperty_ParseProfileID_IdempotentAndSafe(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(42, 99))
	validCount, invalidCount := 0, 0

	// Act
	for range 500 {
		raw := genCandidateIdentifier(rng)
		parsed, err := ParseProfileID(raw)
		if err != nil {
			invalidCount++
			continue
		}
		validCount++
		v := parsed.String()
		if v == "" || strings.Contains(v, "..") || strings.ContainsAny(v, "/\\\x00\n\r") {
			t.Fatalf("ParseProfileID accepted unsafe value %q from %q", v, raw)
		}
		reparsed, err2 := ParseProfileID(v)
		if err2 != nil || reparsed.String() != v {
			t.Fatalf("ParseProfileID not idempotent for %q: err=%v reparsed=%q", v, err2, reparsed.String())
		}
	}

	// Assert
	if validCount == 0 || invalidCount == 0 {
		t.Fatalf("vacuous test detected: validCount=%d invalidCount=%d", validCount, invalidCount)
	}
}

func TestProperty_ReadDataSubset_FullCycleCoversAllPartitions(t *testing.T) {
	// Arrange
	validCount, invalidCount := 0, 0
	prop := func(pctSeed uint8) bool {
		pct := int(pctSeed%100) + 1
		subset, err := ParseReadDataSubset(fmt.Sprintf("%d%%", pct))
		if err != nil {
			return false
		}
		validCount++
		total := 100 / pct
		if total <= 1 {
			return subset.NextRotation("") == "1/1"
		}
		seen := make(map[string]bool, total)
		cursor := ""
		for i := 1; i <= total; i++ {
			cursor = subset.NextRotation(cursor)
			expected := fmt.Sprintf("%d/%d", i, total)
			if cursor != expected || seen[cursor] {
				return false
			}
			seen[cursor] = true
		}
		return len(seen) == total && subset.NextRotation(cursor) == fmt.Sprintf("1/%d", total)
	}

	// Act
	if err := quick.Check(prop, &quick.Config{MaxCount: 300}); err != nil {
		t.Fatalf("ReadDataSubset rotation property failed: %v", err)
	}
	for _, bad := range []string{"0%", "101%", "-5%", "0/10", "11/10", "abc", "0M"} {
		if _, err := ParseReadDataSubset(bad); err == nil {
			t.Fatalf("expected ParseReadDataSubset(%q) to fail", bad)
		}
		invalidCount++
	}

	// Assert
	if validCount == 0 || invalidCount == 0 {
		t.Fatalf("vacuous test detected: validCount=%d invalidCount=%d", validCount, invalidCount)
	}
}

func TestProperty_ParseRetention_EnforcesMinKeepGuardInvariant(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(7, 13))
	validCount, invalidCount := 0, 0

	// Act
	for range 600 {
		cfg := RetentionConfig{
			KeepLast:     rng.IntN(12) - 2,
			KeepDaily:    rng.IntN(12) - 2,
			KeepWeekly:   rng.IntN(8) - 1,
			KeepMonthly:  rng.IntN(8) - 1,
			MinKeepGuard: rng.IntN(6) - 1,
		}
		vr, err := ParseRetention(cfg, "p", "t")
		if err != nil {
			invalidCount++
			continue
		}
		validCount++
		c := vr.Config()
		if c.MinKeepGuard < 1 ||
			c.KeepLast < 0 || c.KeepDaily < 0 || c.KeepWeekly < 0 || c.KeepMonthly < 0 ||
			(c.KeepLast+c.KeepDaily+c.KeepWeekly+c.KeepMonthly) < c.MinKeepGuard {
			t.Fatalf("ParseRetention violated invariant for %+v", c)
		}
	}

	// Assert
	if validCount == 0 || invalidCount == 0 {
		t.Fatalf("vacuous test detected: validCount=%d invalidCount=%d", validCount, invalidCount)
	}
}

func TestProperty_RetentionGroupBy_NoDuplicatesAndNoneAlone(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(101, 202))
	tokens := []string{"host", "paths", "tags", "none", "invalid", ""}
	validCount, invalidCount := 0, 0

	// Act
	for _, counterexample := range []string{"none,tags", "tags,none", "tags,tags", "none,none", "host,host,tags", "tags,", ",tags"} {
		if isValidRetentionGroupBy(counterexample) {
			t.Fatalf("expected counterexample %q to be rejected", counterexample)
		}
		invalidCount++
	}
	for range 500 {
		n := rng.IntN(4) + 1
		parts := make([]string, n)
		for i := range parts {
			parts[i] = tokens[rng.IntN(len(tokens))]
		}
		expr := strings.Join(parts, ",")
		ok := isValidRetentionGroupBy(expr)
		if !ok {
			invalidCount++
			continue
		}
		validCount++
		seen := make(map[string]struct{})
		for _, p := range parts {
			if p == "none" && len(parts) != 1 {
				t.Fatalf("accepted 'none' combined with other tokens: %q", expr)
			}
			if _, dup := seen[p]; dup {
				t.Fatalf("accepted duplicate token in group_by: %q", expr)
			}
			seen[p] = struct{}{}
		}
	}

	// Assert
	if validCount == 0 || invalidCount == 0 {
		t.Fatalf("vacuous test detected: validCount=%d invalidCount=%d", validCount, invalidCount)
	}
}

func TestProperty_NewParsedBoundaryTypes(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(303, 404))
	const hexChars = "0123456789abcdefABCDEF"

	// Act
	snapValid, snapInvalid := 0, 0
	for i := range 400 {
		var raw string
		switch i % 4 {
		case 0:
			raw = "latest"
		case 1:
			n := rng.IntN(60) + 4
			var b strings.Builder
			for range n {
				b.WriteByte(hexChars[rng.IntN(len(hexChars))])
			}
			raw = b.String()
		case 2:
			raw = "--flag-injection"
		default:
			raw = "xyz"
		}
		id, err := ParseSnapshotID(raw)
		if err != nil {
			snapInvalid++
			continue
		}
		snapValid++
		if strings.HasPrefix(id.String(), "-") {
			t.Fatalf("ParseSnapshotID accepted flag-like value %q", id.String())
		}
	}
	if snapValid == 0 || snapInvalid == 0 {
		t.Fatalf("vacuous SnapshotID test: valid=%d invalid=%d", snapValid, snapInvalid)
	}

	// Act
	schedValid, schedInvalid := 0, 0
	for _, s := range []string{"", "hourly", "daily", "Sun *-*-* 03:00:00", "*-*-01 04:00:00", "hourly\nExecStart=/bin/sh", "bad;cmd", strings.Repeat("a", 129)} {
		if _, err := ParseScheduleExpr(s); err == nil {
			schedValid++
		} else {
			schedInvalid++
		}
	}
	if schedValid == 0 || schedInvalid == 0 {
		t.Fatalf("vacuous ScheduleExpr test: valid=%d invalid=%d", schedValid, schedInvalid)
	}

	keyValid, keyInvalid := 0, 0
	for _, k := range []string{"kura:profile:work:local", "kura:profile:p1:gdrive", "other:profile:a:b", "kura:profile:a..b:local", ""} {
		if parsed, err := ParseKeyringKey(k); err == nil {
			keyValid++
			if !parsed.MatchesNamespace("work", "local") && k == "kura:profile:work:local" {
				t.Fatalf("expected MatchesNamespace to succeed for %q", k)
			}
		} else {
			keyInvalid++
		}
	}
	if keyValid == 0 || keyInvalid == 0 {
		t.Fatalf("vacuous KeyringKey test: valid=%d invalid=%d", keyValid, keyInvalid)
	}

	remValid, remInvalid := 0, 0
	for _, r := range []string{"kura-gdrive", "remote_1.prod", "", "../evil", "bad:remote", "-dash"} {
		if _, err := ParseRcloneRemoteName(r); err == nil {
			remValid++
		} else {
			remInvalid++
		}
	}
	if remValid == 0 || remInvalid == 0 {
		t.Fatalf("vacuous RcloneRemoteName test: valid=%d invalid=%d", remValid, remInvalid)
	}

	idemValid, idemInvalid := 0, 0
	for _, k := range []string{"req-123", "backup:work:local:2026-12-06", "", "has space", "bad\nkey", strings.Repeat("x", 129)} {
		if _, err := ParseIdempotencyKey(k); err == nil {
			idemValid++
		} else {
			idemInvalid++
		}
	}
	if idemValid == 0 || idemInvalid == 0 {
		t.Fatalf("vacuous IdempotencyKey test: valid=%d invalid=%d", idemValid, idemInvalid)
	}

	if _, err := ParseTriggerSource("manual"); err != nil {
		t.Fatalf("expected manual trigger to pass: %v", err)
	}
	if _, err := ParseTriggerSource("schedule"); err != nil {
		t.Fatalf("expected schedule trigger to pass: %v", err)
	}
	if _, err := ParseTriggerSource("cron"); err == nil {
		t.Fatalf("expected invalid trigger to fail")
	}

	if m, err := ParseMaintenanceMode("prune"); err != nil || m.Operation() != RunOpPrune {
		t.Fatalf("expected prune mode to pass: %v", err)
	}
	if m, err := ParseMaintenanceMode("check"); err != nil || m.Operation() != RunOpCheck {
		t.Fatalf("expected check mode to pass: %v", err)
	}
	if _, err := ParseMaintenanceMode("drop-all"); err == nil {
		t.Fatalf("expected invalid mode to fail")
	}
}

func TestProperty_ExpandHomePathAndSafePaths(t *testing.T) {
	// Arrange
	tmpBase := t.TempDir()
	protectedDir := filepath.Join(tmpBase, "protected")
	if err := os.MkdirAll(protectedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	symlinkDir := filepath.Join(tmpBase, "link")
	if err := os.Symlink(protectedDir, symlinkDir); err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no user home dir in environment")
	}

	// Act
	for i := range 300 {
		var raw string
		switch i % 4 {
		case 0:
			raw = "~"
		case 1:
			raw = fmt.Sprintf("~/docs/sub-%d", i)
		case 2:
			raw = fmt.Sprintf(`~\docs\sub-%d`, i)
		default:
			raw = fmt.Sprintf("/abs/path/%d", i)
		}
		expanded, expErr := ExpandHomePath(raw)
		if expErr != nil {
			t.Fatalf("ExpandHomePath(%q) failed: %v", raw, expErr)
		}
		if strings.HasPrefix(expanded, "~") {
			t.Fatalf("ExpandHomePath(%q) leaked leading tilde: %q", raw, expanded)
		}
	}

	// Act
	restoreValid, restoreInvalid := 0, 0
	for i := range 300 {
		var raw string
		switch i % 6 {
		case 0:
			raw = filepath.Join(tmpBase, fmt.Sprintf("restore-%d", i))
		case 1:
			raw = "/"
		case 2:
			raw = "relative/path"
		case 3:
			raw = symlinkDir
		case 4:
			raw = filepath.Join(tmpBase, "bad\x00dir")
		default:
			raw = ""
		}
		sp, perr := ParseSafeRestoreDir(raw)
		if perr != nil {
			restoreInvalid++
			continue
		}
		restoreValid++
		if !filepath.IsAbs(sp.String()) || isRootPath(sp.String()) {
			t.Fatalf("ParseSafeRestoreDir accepted unsafe path %q", sp.String())
		}
	}
	if restoreValid == 0 || restoreInvalid == 0 {
		t.Fatalf("vacuous ParseSafeRestoreDir test: valid=%d invalid=%d", restoreValid, restoreInvalid)
	}

	diagValid, diagInvalid := 0, 0
	for i := range 300 {
		var raw string
		switch i % 5 {
		case 0:
			raw = filepath.Join(tmpBase, fmt.Sprintf("diag-%d.zip", i))
		case 1:
			raw = filepath.Join(protectedDir, fmt.Sprintf("leak-%d.zip", i))
		case 2:
			raw = filepath.Join(tmpBase, "not-a-zip.txt")
		case 3:
			raw = "relative.zip"
		default:
			raw = filepath.Join(tmpBase, "bad\nname.zip")
		}
		if _, derr := ParseSafeDiagnosticZipPath(raw, protectedDir); derr != nil {
			diagInvalid++
		} else {
			diagValid++
		}
	}
	if diagValid == 0 || diagInvalid == 0 {
		t.Fatalf("vacuous ParseSafeDiagnosticZipPath test: valid=%d invalid=%d", diagValid, diagInvalid)
	}
}

func TestProperty_StatefulBusinessRules_ProfileAndRunRecordInvariants(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(777, 888))
	boolPtr := func(b bool) *bool { return &b }
	validProfileCount, invalidProfileCount := 0, 0

	// Act
	for range 400 {
		p := Profile{
			ID:      "work",
			Name:    "Work",
			Enabled: true,
			Targets: []TargetConfig{
				{
					ID:      "local",
					Type:    "local",
					Primary: true,
					Mode:    TargetModeReadWrite,
					Enabled: true,
					Retention: RetentionConfig{
						GroupBy:      "tags",
						KeepLast:     5,
						MinKeepGuard: 1,
					},
					Recovery: RecoveryConfig{
						AutoUnlockStaleMinutes: 30,
						RetryMaxAttempts:       4,
						RetryInitialDelaySec:   5,
					},
				},
			},
		}

		switch rng.IntN(9) {
		case 0:
		case 1:
			p.Targets[0].Enabled = false
		case 2:
			p.Targets[0].InheritSelection = boolPtr(true)
		case 3:
			p.Targets[0].InheritRetention = boolPtr(true)
		case 4:
			p.Targets[0].Recovery.RetryMaxAttempts = MaxRetryMaxAttempts + 1
		case 5:
			p.Targets[0].Recovery.RetryInitialDelaySec = MaxRetryInitialDelaySec + 1
		case 6:
			p.Targets[0].Recovery.AutoUnlockStaleMinutes = MaxAutoUnlockStaleMinutes + 1
		case 7:
			p.Targets[0].Retention.MinKeepGuard = 0
		case 8:
			p.Targets = append(p.Targets, TargetConfig{
				ID:               "gdrive",
				Type:             "gdrive",
				Primary:          false,
				Mode:             TargetModeReadWrite,
				Enabled:          true,
				InheritRetention: boolPtr(true),
			})
		}

		err := CheckProfileInvariants(p)
		if err != nil {
			invalidProfileCount++
			continue
		}
		validProfileCount++
		primaries := 0
		for _, tgt := range p.Targets {
			if tgt.Primary {
				primaries++
				if !tgt.Enabled {
					t.Fatalf("invariant broken: disabled primary accepted")
				}
				if (tgt.InheritSelection != nil && *tgt.InheritSelection) || (tgt.InheritRetention != nil && *tgt.InheritRetention) {
					t.Fatalf("invariant broken: inheriting primary accepted")
				}
			}
			if tgt.Recovery.RetryMaxAttempts > MaxRetryMaxAttempts ||
				tgt.Recovery.RetryInitialDelaySec > MaxRetryInitialDelaySec ||
				tgt.Recovery.AutoUnlockStaleMinutes > MaxAutoUnlockStaleMinutes {
				t.Fatalf("invariant broken: unbounded recovery config accepted: %+v", tgt.Recovery)
			}
		}
		if primaries != 1 {
			t.Fatalf("invariant broken: primaries=%d", primaries)
		}
	}

	// Act
	validRunCount, invalidRunCount := 0, 0
	baseTime := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	for range 400 {
		fin := baseTime.Add(time.Duration(rng.IntN(60)) * time.Second)
		rec := RunRecord{
			ID:         "run-1",
			ProfileID:  "work",
			TargetID:   "local",
			Status:     RunStatusSuccess,
			StartedAt:  baseTime,
			FinishedAt: &fin,
		}
		switch rng.IntN(8) {
		case 0:
		case 1:
			rec.Status = RunStatusRunning
			rec.FinishedAt = nil
		case 2:
			rec.Status = RunStatusRunning
		case 3:
			rec.Status = RunStatusSuccess
			rec.FinishedAt = nil
		case 4:
			rec.ID = ""
		case 5:
			rec.Status = RunStatus("unknown")
		case 6:
			earlier := baseTime.Add(-time.Second)
			rec.FinishedAt = &earlier
		case 7:
			rec.BytesAdded = -1
		}
		if err := CheckRunRecordInvariants(rec); err != nil {
			invalidRunCount++
		} else {
			validRunCount++
		}
	}

	// Assert
	if validProfileCount == 0 || invalidProfileCount == 0 {
		t.Fatalf("vacuous profile invariant test: valid=%d invalid=%d", validProfileCount, invalidProfileCount)
	}
	if validRunCount == 0 || invalidRunCount == 0 {
		t.Fatalf("vacuous run record invariant test: valid=%d invalid=%d", validRunCount, invalidRunCount)
	}
}

func TestProperty_UploadLimitConversionAndInvariants(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(505, 606))
	units := []UploadLimitUnit{"", UploadLimitUnitKbps, UploadLimitUnitMbps, UploadLimitUnitKiB, UploadLimitUnitMiB, UploadLimitUnit("mbps")}
	validCount, invalidCount := 0, 0

	// Act
	for range 400 {
		val := rng.IntN(200_000) - 10
		unit := units[rng.IntN(len(units))]
		kib := ConvertUploadLimitToKiB(val, unit)
		if kib < 0 || kib > MaxUploadLimitKiB {
			t.Fatalf("ConvertUploadLimitToKiB(%d, %q) out of bounds: %d", val, unit, kib)
		}

		rec := RecoveryConfig{
			UploadLimitValue: val,
			UploadLimitUnit:  unit,
			UploadLimitKiB:   kib,
		}
		if rng.IntN(10) == 0 {
			rec.UploadLimitKiB = MaxUploadLimitKiB + 1
		}
		err := checkRecoveryBounds(rec)
		if err != nil {
			invalidCount++
			continue
		}
		validCount++
		if rec.UploadLimitValue < 0 || rec.UploadLimitKiB < 0 || rec.UploadLimitKiB > MaxUploadLimitKiB || !IsValidUploadLimitUnit(rec.UploadLimitUnit) {
			t.Fatalf("checkRecoveryBounds accepted invalid recovery config: %+v", rec)
		}
	}

	// Assert
	if validCount == 0 || invalidCount == 0 {
		t.Fatalf("vacuous upload limit invariant test: valid=%d invalid=%d", validCount, invalidCount)
	}
}
