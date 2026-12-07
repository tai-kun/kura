package domain

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func TestParseStructuredSchedule_ValidFormats(t *testing.T) {
	// Arrange
	cases := []struct {
		raw  string
		want StructuredSchedule
	}{
		{
			raw:  "hourly",
			want: StructuredSchedule{Kind: ScheduleKindHourly, Minute: 0},
		},
		{
			raw:  "*-*-* *:15:00",
			want: StructuredSchedule{Kind: ScheduleKindHourly, Minute: 15},
		},
		{
			raw:  "*-*-* *:00:00",
			want: StructuredSchedule{Kind: ScheduleKindHourly, Minute: 0},
		},
		{
			raw:  "daily",
			want: StructuredSchedule{Kind: ScheduleKindDaily, Hour: 0, Minute: 0},
		},
		{
			raw:  "daily 03:30",
			want: StructuredSchedule{Kind: ScheduleKindDaily, Hour: 3, Minute: 30},
		},
		{
			raw:  "*-*-* 23:59:00",
			want: StructuredSchedule{Kind: ScheduleKindDaily, Hour: 23, Minute: 59},
		},
		{
			raw:  "weekly",
			want: StructuredSchedule{Kind: ScheduleKindWeekly, Weekday: time.Monday, Hour: 0, Minute: 0},
		},
		{
			raw:  "weekly Sun 03:00",
			want: StructuredSchedule{Kind: ScheduleKindWeekly, Weekday: time.Sunday, Hour: 3, Minute: 0},
		},
		{
			raw:  "weekly Sat 22:45",
			want: StructuredSchedule{Kind: ScheduleKindWeekly, Weekday: time.Saturday, Hour: 22, Minute: 45},
		},
		{
			raw:  "Sun *-*-* 03:00:00",
			want: StructuredSchedule{Kind: ScheduleKindWeekly, Weekday: time.Sunday, Hour: 3, Minute: 0},
		},
		{
			raw:  "Wed *-*-* 14:20:00",
			want: StructuredSchedule{Kind: ScheduleKindWeekly, Weekday: time.Wednesday, Hour: 14, Minute: 20},
		},
		{
			raw:  "*-*-01 04:00:00",
			want: StructuredSchedule{Kind: ScheduleKindMonthly, Day: 1, Hour: 4, Minute: 0},
		},
		{
			raw:  "*-*-31 18:45:00",
			want: StructuredSchedule{Kind: ScheduleKindMonthly, Day: 31, Hour: 18, Minute: 45},
		},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			// Act
			got, ok := ParseStructuredSchedule(tc.raw)

			// Assert
			if !ok {
				t.Fatalf("ParseStructuredSchedule(%q) returned ok=false, want true", tc.raw)
			}
			if got != tc.want {
				t.Fatalf("ParseStructuredSchedule(%q) = %+v, want %+v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestParseStructuredSchedule_RejectsInvalidAndOutOfRange(t *testing.T) {
	// Arrange
	invalid := []string{
		"",
		"   ",
		"daily 24:00",
		"daily 25:00",
		"daily 12:60",
		"*-*-* *:60:00",
		"*-*-* 24:00:00",
		"*-*-* 12:60:00",
		"*-*-* 12:00:30",
		"weekly Sun 25:00",
		"weekly Funday 03:00",
		"Sun *-*-* 24:00:00",
		"*-*-00 04:00:00",
		"*-*-32 04:00:00",
		"*-*-15 25:00:00",
		"Mon..Fri *-*-* 09:00:00",
		"*:0/15",
	}

	for _, raw := range invalid {
		t.Run(raw, func(t *testing.T) {
			// Act
			_, ok := ParseStructuredSchedule(raw)

			// Assert
			if ok {
				t.Fatalf("ParseStructuredSchedule(%q) unexpectedly succeeded", raw)
			}
		})
	}
}

func TestParseScheduleExpr_RejectsOutOfRangeTimes(t *testing.T) {
	// Arrange
	valid := []string{
		"",
		"hourly",
		"*-*-* *:15:00",
		"daily 03:30",
		"weekly Sun 03:00",
		"Sun *-*-* 03:00:00",
		"*-*-01 04:00:00",
		"Mon..Fri *-*-* 09:00:00",
		"*:0/15",
	}
	invalid := []string{
		"daily 25:00",
		"daily 12:60",
		"*-*-* *:60:00",
		"Sun *-*-* 24:00:00",
		"*-*-00 04:00:00",
		"*-*-32 04:00:00",
		"*-*-01 04:00:60",
	}

	// Act & Assert
	for _, s := range valid {
		if _, err := ParseScheduleExpr(s); err != nil {
			t.Fatalf("ParseScheduleExpr(%q) unexpectedly failed: %v", s, err)
		}
	}
	for _, s := range invalid {
		if _, err := ParseScheduleExpr(s); err == nil {
			t.Fatalf("ParseScheduleExpr(%q) expected error for out-of-range schedule", s)
		}
	}
}

func TestConvertUploadLimitToKiB(t *testing.T) {
	// Arrange
	cases := []struct {
		name  string
		value int
		unit  UploadLimitUnit
		want  int
	}{
		{name: "zero value", value: 0, unit: UploadLimitUnitMbps, want: 0},
		{name: "negative value", value: -5, unit: UploadLimitUnitMbps, want: 0},
		{name: "small kbps clamps to 1", value: 1, unit: UploadLimitUnitKbps, want: 1},
		{name: "8 kbps", value: 8, unit: UploadLimitUnitKbps, want: 1},
		{name: "1024 kbps", value: 1024, unit: UploadLimitUnitKbps, want: 125},
		{name: "10 Mbps default", value: 10, unit: UploadLimitUnitMbps, want: 1220},
		{name: "100 Mbps", value: 100, unit: UploadLimitUnitMbps, want: 12207},
		{name: "KiB passthrough", value: 4096, unit: UploadLimitUnitKiB, want: 4096},
		{name: "MiB to KiB", value: 10, unit: UploadLimitUnitMiB, want: 10240},
		{name: "caps at MaxUploadLimitKiB", value: 100_000, unit: UploadLimitUnitMiB, want: MaxUploadLimitKiB},
		{name: "prevents int64 overflow", value: math.MaxInt, unit: UploadLimitUnitMbps, want: MaxUploadLimitKiB},
		{name: "unknown unit returns 0", value: 10, unit: UploadLimitUnit("mbps"), want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := ConvertUploadLimitToKiB(tc.value, tc.unit)

			// Assert
			if got != tc.want {
				t.Fatalf("ConvertUploadLimitToKiB(%d, %q) = %d, want %d", tc.value, tc.unit, got, tc.want)
			}
		})
	}
}

func TestRecoveryConfig_NormalizeUploadLimit(t *testing.T) {
	t.Run("syncs KiB when unit is set", func(t *testing.T) {
		// Arrange
		rec := RecoveryConfig{
			UploadLimitValue: 10,
			UploadLimitUnit:  UploadLimitUnitMbps,
		}

		// Act
		rec.NormalizeUploadLimit()

		// Assert
		if rec.UploadLimitKiB != 1220 {
			t.Fatalf("expected UploadLimitKiB=1220, got %d", rec.UploadLimitKiB)
		}
	})

	t.Run("preserves legacy KiB-only config when unit is empty", func(t *testing.T) {
		// Arrange
		rec := RecoveryConfig{
			UploadLimitKiB: 4096,
		}

		// Act
		rec.NormalizeUploadLimit()

		// Assert
		if rec.UploadLimitKiB != 4096 {
			t.Fatalf("expected legacy UploadLimitKiB=4096 preserved, got %d", rec.UploadLimitKiB)
		}
	})

	t.Run("keeps explicit unlimited zero", func(t *testing.T) {
		// Arrange
		rec := RecoveryConfig{
			UploadLimitKiB:   1220,
			UploadLimitValue: 0,
			UploadLimitUnit:  UploadLimitUnitMbps,
		}

		// Act
		rec.NormalizeUploadLimit()

		// Assert
		if rec.UploadLimitKiB != 0 {
			t.Fatalf("expected UploadLimitKiB=0 for unlimited, got %d", rec.UploadLimitKiB)
		}
	})
}

func TestStructuredSchedule_SystemdOnCalendarAndOptionalSeconds(t *testing.T) {
	// Arrange
	cases := []struct {
		raw  string
		want string
	}{
		{raw: "hourly", want: "hourly"},
		{raw: "*-*-* *:00", want: "hourly"},
		{raw: "*-*-* *:15", want: "*-*-* *:15:00"},
		{raw: "*-*-* *:15:00", want: "*-*-* *:15:00"},
		{raw: "daily", want: "*-*-* 00:00:00"},
		{raw: "daily 03:30", want: "*-*-* 03:30:00"},
		{raw: "daily 03:30:00", want: "*-*-* 03:30:00"},
		{raw: "*-*-* 03:30", want: "*-*-* 03:30:00"},
		{raw: "weekly", want: "Mon *-*-* 00:00:00"},
		{raw: "weekly Sun 03:00", want: "Sun *-*-* 03:00:00"},
		{raw: "weekly Sun 03:00:00", want: "Sun *-*-* 03:00:00"},
		{raw: "Sun *-*-* 03:00", want: "Sun *-*-* 03:00:00"},
		{raw: "*-*-01 04:00", want: "*-*-01 04:00:00"},
		{raw: "*-*-15 04:30:00", want: "*-*-15 04:30:00"},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			// Act
			sched, ok := ParseStructuredSchedule(tc.raw)

			// Assert
			if !ok {
				t.Fatalf("ParseStructuredSchedule(%q) failed", tc.raw)
			}
			if got := sched.SystemdOnCalendar(); got != tc.want {
				t.Fatalf("SystemdOnCalendar(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCheckRecoveryBounds_RejectsExcessiveUploadLimitValueBeforeClamp(t *testing.T) {
	// Arrange
	excessive := RecoveryConfig{
		UploadLimitValue: 100_000,
		UploadLimitUnit:  UploadLimitUnitMiB,
	}
	excessive.NormalizeUploadLimit()
	maxAllowed := RecoveryConfig{
		UploadLimitValue: 81920,
		UploadLimitUnit:  UploadLimitUnitMbps,
	}
	maxAllowed.NormalizeUploadLimit()
	zeroWithUnit := RecoveryConfig{
		UploadLimitValue: 0,
		UploadLimitUnit:  UploadLimitUnitMbps,
	}

	// Act
	errExcessive := checkRecoveryBounds(excessive)
	errAllowed := checkRecoveryBounds(maxAllowed)
	encoded, marshalErr := json.Marshal(zeroWithUnit)

	// Assert
	if ErrorCode(errExcessive) != ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for excessive UploadLimitValue even after NormalizeUploadLimit, got %v", errExcessive)
	}
	if errAllowed != nil {
		t.Fatalf("expected max allowed Mbps to pass, got %v", errAllowed)
	}
	if marshalErr != nil || !strings.Contains(string(encoded), `"uploadLimitValue":0`) {
		t.Fatalf("expected JSON to preserve uploadLimitValue:0, got %s err=%v", string(encoded), marshalErr)
	}
}
