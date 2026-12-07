package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ScheduleKind identifies the recurrence granularity of a StructuredSchedule.
type ScheduleKind string

const (
	ScheduleKindHourly  ScheduleKind = "hourly"
	ScheduleKindDaily   ScheduleKind = "daily"
	ScheduleKindWeekly  ScheduleKind = "weekly"
	ScheduleKindMonthly ScheduleKind = "monthly"
)

// StructuredSchedule represents a parsed calendar schedule translatable across Linux, macOS, and Windows schedulers.
type StructuredSchedule struct {
	Kind    ScheduleKind
	Weekday time.Weekday
	Day     int
	Hour    int
	Minute  int
}

// SystemdOnCalendar formats the schedule as a canonical systemd OnCalendar expression.
func (s StructuredSchedule) SystemdOnCalendar() string {
	switch s.Kind {
	case ScheduleKindHourly:
		if s.Minute == 0 {
			return "hourly"
		}
		return fmt.Sprintf("*-*-* *:%02d:00", s.Minute)
	case ScheduleKindDaily:
		return fmt.Sprintf("*-*-* %02d:%02d:00", s.Hour, s.Minute)
	case ScheduleKindWeekly:
		return fmt.Sprintf("%s *-*-* %02d:%02d:00", s.Weekday.String()[:3], s.Hour, s.Minute)
	case ScheduleKindMonthly:
		return fmt.Sprintf("*-*-%02d %02d:%02d:00", s.Day, s.Hour, s.Minute)
	default:
		return "hourly"
	}
}

var (
	hhmmOptSecRe = regexp.MustCompile(`^(\d+):(\d+)(?::(\d+))?$`)
	hourlyMinRe  = regexp.MustCompile(`^\*:(\d+)(?::(\d+))?$`)
	monthlyDayRe = regexp.MustCompile(`^\*-\*-(\d+)$`)
)

// ParseStructuredSchedule parses supported Kura schedule expressions into a StructuredSchedule.
func ParseStructuredSchedule(raw string) (StructuredSchedule, bool) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return StructuredSchedule{}, false
	}

	switch len(fields) {
	case 1:
		switch strings.ToLower(fields[0]) {
		case "hourly":
			return StructuredSchedule{Kind: ScheduleKindHourly, Minute: 0}, true
		case "daily":
			return StructuredSchedule{Kind: ScheduleKindDaily, Hour: 0, Minute: 0}, true
		case "weekly":
			return StructuredSchedule{Kind: ScheduleKindWeekly, Weekday: time.Monday, Hour: 0, Minute: 0}, true
		default:
			return StructuredSchedule{}, false
		}

	case 2:
		firstLower := strings.ToLower(fields[0])
		if firstLower == "daily" {
			h, m, ok := parseHourMinuteOptionalZeroSec(fields[1])
			if !ok {
				return StructuredSchedule{}, false
			}
			return StructuredSchedule{Kind: ScheduleKindDaily, Hour: h, Minute: m}, true
		}
		if fields[0] == "*-*-*" {
			if m, ok := parseHourlyMinuteOptionalZeroSec(fields[1]); ok {
				return StructuredSchedule{Kind: ScheduleKindHourly, Minute: m}, true
			}
			h, m, ok := parseHourMinuteOptionalZeroSec(fields[1])
			if !ok {
				return StructuredSchedule{}, false
			}
			return StructuredSchedule{Kind: ScheduleKindDaily, Hour: h, Minute: m}, true
		}
		if match := monthlyDayRe.FindStringSubmatch(fields[0]); match != nil {
			day, err := strconv.Atoi(match[1])
			if err != nil || day < 1 || day > 31 {
				return StructuredSchedule{}, false
			}
			h, m, ok := parseHourMinuteOptionalZeroSec(fields[1])
			if !ok {
				return StructuredSchedule{}, false
			}
			return StructuredSchedule{Kind: ScheduleKindMonthly, Day: day, Hour: h, Minute: m}, true
		}
		return StructuredSchedule{}, false

	case 3:
		if strings.EqualFold(fields[0], "weekly") {
			wd, ok := parseWeekdayToken(fields[1])
			if !ok {
				return StructuredSchedule{}, false
			}
			h, m, ok := parseHourMinuteOptionalZeroSec(fields[2])
			if !ok {
				return StructuredSchedule{}, false
			}
			return StructuredSchedule{Kind: ScheduleKindWeekly, Weekday: wd, Hour: h, Minute: m}, true
		}
		if fields[1] == "*-*-*" {
			wd, ok := parseWeekdayToken(fields[0])
			if !ok {
				return StructuredSchedule{}, false
			}
			h, m, ok := parseHourMinuteOptionalZeroSec(fields[2])
			if !ok {
				return StructuredSchedule{}, false
			}
			return StructuredSchedule{Kind: ScheduleKindWeekly, Weekday: wd, Hour: h, Minute: m}, true
		}
		return StructuredSchedule{}, false

	default:
		return StructuredSchedule{}, false
	}
}

func parseHourMinuteOptionalZeroSec(s string) (int, int, bool) {
	match := hhmmOptSecRe.FindStringSubmatch(s)
	if match == nil {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(match[1])
	m, err2 := strconv.Atoi(match[2])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	if match[3] != "" {
		sec, err3 := strconv.Atoi(match[3])
		if err3 != nil || sec != 0 {
			return 0, 0, false
		}
	}
	return h, m, true
}

func parseHourlyMinuteOptionalZeroSec(s string) (int, bool) {
	match := hourlyMinRe.FindStringSubmatch(s)
	if match == nil {
		return 0, false
	}
	m, err := strconv.Atoi(match[1])
	if err != nil || m < 0 || m > 59 {
		return 0, false
	}
	if match[2] != "" {
		sec, err2 := strconv.Atoi(match[2])
		if err2 != nil || sec != 0 {
			return 0, false
		}
	}
	return m, true
}

func parseWeekdayToken(s string) (time.Weekday, bool) {
	switch strings.ToLower(s) {
	case "sun", "sunday":
		return time.Sunday, true
	case "mon", "monday":
		return time.Monday, true
	case "tue", "tuesday":
		return time.Tuesday, true
	case "wed", "wednesday":
		return time.Wednesday, true
	case "thu", "thursday":
		return time.Thursday, true
	case "fri", "friday":
		return time.Friday, true
	case "sat", "saturday":
		return time.Saturday, true
	default:
		return 0, false
	}
}

//declscope:shared // shared schedule time range validator across validated.go and schedule.go
func hasOutOfRangeScheduleTime(expr string) bool {
	for _, tok := range strings.Fields(expr) {
		if match := hhmmOptSecRe.FindStringSubmatch(tok); match != nil {
			h, err1 := strconv.Atoi(match[1])
			m, err2 := strconv.Atoi(match[2])
			if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
				return true
			}
			if match[3] != "" {
				sec, err3 := strconv.Atoi(match[3])
				if err3 != nil || sec < 0 || sec > 59 {
					return true
				}
			}
		}
		if match := hourlyMinRe.FindStringSubmatch(tok); match != nil {
			m, err1 := strconv.Atoi(match[1])
			if err1 != nil || m < 0 || m > 59 {
				return true
			}
			if match[2] != "" {
				sec, err2 := strconv.Atoi(match[2])
				if err2 != nil || sec < 0 || sec > 59 {
					return true
				}
			}
		}
		if match := monthlyDayRe.FindStringSubmatch(tok); match != nil {
			day, err := strconv.Atoi(match[1])
			if err != nil || day < 1 || day > 31 {
				return true
			}
		}
	}
	return false
}
