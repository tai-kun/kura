package domain

import (
	"fmt"
	"strings"
	"testing"
	"testing/quick"
)

func TestProperty_ParseProfileID_IdempotentAndSafe(t *testing.T) {
	// Arrange
	prop := func(raw string) bool {
		parsed, err := ParseProfileID(raw)
		if err != nil {
			return true
		}
		v := parsed.String()
		if v == "" || strings.Contains(v, "..") || strings.ContainsAny(v, "/\\\x00\n\r") {
			return false
		}
		reparsed, err2 := ParseProfileID(v)
		return err2 == nil && reparsed.String() == v
	}

	// Act & Assert
	if err := quick.Check(prop, &quick.Config{MaxCount: 300}); err != nil {
		t.Fatalf("ParseProfileID property failed: %v", err)
	}
}

func TestProperty_ReadDataSubset_FullCycleCoversAllPartitions(t *testing.T) {
	// Arrange
	prop := func(pctSeed uint8) bool {
		pct := int(pctSeed%100) + 1
		subset, err := ParseReadDataSubset(fmt.Sprintf("%d%%", pct))
		if err != nil {
			return false
		}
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

	// Act & Assert
	if err := quick.Check(prop, &quick.Config{MaxCount: 200}); err != nil {
		t.Fatalf("ReadDataSubset rotation property failed: %v", err)
	}
}

func TestProperty_ParseRetention_EnforcesMinKeepGuardInvariant(t *testing.T) {
	// Arrange
	prop := func(last, daily, weekly, monthly, guard int8) bool {
		cfg := RetentionConfig{
			KeepLast:     int(last),
			KeepDaily:    int(daily),
			KeepWeekly:   int(weekly),
			KeepMonthly:  int(monthly),
			MinKeepGuard: int(guard),
		}
		vr, err := ParseRetention(cfg, "p", "t")
		if err != nil {
			return true
		}
		c := vr.Config()
		return c.MinKeepGuard >= 1 &&
			c.KeepLast >= 0 && c.KeepDaily >= 0 && c.KeepWeekly >= 0 && c.KeepMonthly >= 0 &&
			(c.KeepLast+c.KeepDaily+c.KeepWeekly+c.KeepMonthly) >= c.MinKeepGuard
	}

	// Act & Assert
	if err := quick.Check(prop, &quick.Config{MaxCount: 300}); err != nil {
		t.Fatalf("ParseRetention invariant property failed: %v", err)
	}
}
