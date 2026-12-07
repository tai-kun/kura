package platform

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
)

const defaultFallbackIntervalSec = 3600

// RenderLaunchdPlist renders a macOS launchd plist using StartCalendarInterval for structured schedules
// and falling back to a 3600-second StartInterval for unrecognized custom expressions.
func RenderLaunchdPlist(label string, job domain.ScheduleJob) string {
	escapedLabel := mustEscapeXMLText(label)
	var args strings.Builder
	for _, a := range job.Command {
		fmt.Fprintf(&args, "    <string>%s</string>\n", mustEscapeXMLText(a))
	}

	var scheduleBlock strings.Builder
	if sched, ok := domain.ParseStructuredSchedule(job.OnCalendar); ok {
		scheduleBlock.WriteString("  <key>StartCalendarInterval</key>\n")
		scheduleBlock.WriteString("  <dict>\n")
		switch sched.Kind {
		case domain.ScheduleKindHourly:
			fmt.Fprintf(&scheduleBlock, "    <key>Minute</key>\n    <integer>%d</integer>\n", sched.Minute)
		case domain.ScheduleKindDaily:
			fmt.Fprintf(&scheduleBlock, "    <key>Hour</key>\n    <integer>%d</integer>\n", sched.Hour)
			fmt.Fprintf(&scheduleBlock, "    <key>Minute</key>\n    <integer>%d</integer>\n", sched.Minute)
		case domain.ScheduleKindWeekly:
			// launchd Weekday uses 0=Sunday..6=Saturday, matching Go's time.Weekday directly.
			fmt.Fprintf(&scheduleBlock, "    <key>Weekday</key>\n    <integer>%d</integer>\n", int(sched.Weekday))
			fmt.Fprintf(&scheduleBlock, "    <key>Hour</key>\n    <integer>%d</integer>\n", sched.Hour)
			fmt.Fprintf(&scheduleBlock, "    <key>Minute</key>\n    <integer>%d</integer>\n", sched.Minute)
		case domain.ScheduleKindMonthly:
			fmt.Fprintf(&scheduleBlock, "    <key>Day</key>\n    <integer>%d</integer>\n", sched.Day)
			fmt.Fprintf(&scheduleBlock, "    <key>Hour</key>\n    <integer>%d</integer>\n", sched.Hour)
			fmt.Fprintf(&scheduleBlock, "    <key>Minute</key>\n    <integer>%d</integer>\n", sched.Minute)
		}
		scheduleBlock.WriteString("  </dict>")
	} else {
		fmt.Fprintf(&scheduleBlock, "  <key>StartInterval</key>\n  <integer>%d</integer>", defaultFallbackIntervalSec)
	}

	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
%s  </array>
%s
  <key>RunAtLoad</key>
  <false/>
</dict>
</plist>
`, escapedLabel, args.String(), scheduleBlock.String())
}

// RenderWindowsTaskXML renders a Windows Task Scheduler 2.0 XML definition using the current time as the start boundary baseline.
func RenderWindowsTaskXML(job domain.ScheduleJob) string {
	return RenderWindowsTaskXMLAt(job, time.Now())
}

// RenderWindowsTaskXMLAt renders a Windows Task Scheduler 2.0 XML definition with StartBoundary computed relative to now.
func RenderWindowsTaskXMLAt(job domain.ScheduleJob, now time.Time) string {
	var trigger strings.Builder
	sched, ok := domain.ParseStructuredSchedule(job.OnCalendar)
	if !ok {
		sched = domain.StructuredSchedule{Kind: domain.ScheduleKindHourly, Minute: 0}
	}
	startBoundary := nextWindowsStartBoundary(sched, now)

	// Task Scheduler 2.0 XSD CalendarTrigger sequence: Enabled -> StartBoundary -> Repetition -> ScheduleBy*.
	switch sched.Kind {
	case domain.ScheduleKindHourly:
		fmt.Fprintf(&trigger, `    <CalendarTrigger>
      <Enabled>true</Enabled>
      <StartBoundary>%s</StartBoundary>
      <Repetition>
        <Interval>PT1H</Interval>
        <Duration>P1D</Duration>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
      <ScheduleByDay>
        <DaysInterval>1</DaysInterval>
      </ScheduleByDay>
    </CalendarTrigger>`, startBoundary)
	case domain.ScheduleKindDaily:
		fmt.Fprintf(&trigger, `    <CalendarTrigger>
      <Enabled>true</Enabled>
      <StartBoundary>%s</StartBoundary>
      <ScheduleByDay>
        <DaysInterval>1</DaysInterval>
      </ScheduleByDay>
    </CalendarTrigger>`, startBoundary)
	case domain.ScheduleKindWeekly:
		fmt.Fprintf(&trigger, `    <CalendarTrigger>
      <Enabled>true</Enabled>
      <StartBoundary>%s</StartBoundary>
      <ScheduleByWeek>
        <DaysOfWeek>
          <%s />
        </DaysOfWeek>
        <WeeksInterval>1</WeeksInterval>
      </ScheduleByWeek>
    </CalendarTrigger>`, startBoundary, sched.Weekday.String())
	case domain.ScheduleKindMonthly:
		fmt.Fprintf(&trigger, `    <CalendarTrigger>
      <Enabled>true</Enabled>
      <StartBoundary>%s</StartBoundary>
      <ScheduleByMonth>
        <DaysOfMonth>
          <Day>%d</Day>
        </DaysOfMonth>
        <Months>
          <January />
          <February />
          <March />
          <April />
          <May />
          <June />
          <July />
          <August />
          <September />
          <October />
          <November />
          <December />
        </Months>
      </ScheduleByMonth>
    </CalendarTrigger>`, startBoundary, sched.Day)
	}

	var commandXML, argsXML string
	if len(job.Command) > 0 {
		commandXML = mustEscapeXMLText(job.Command[0])
	}
	if len(job.Command) > 1 {
		argsXML = fmt.Sprintf("\n      <Arguments>%s</Arguments>", mustEscapeXMLText(formatWindowsArgs(job.Command[1:])))
	}

	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers>
%s
  </Triggers>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <Enabled>true</Enabled>
    <Hidden>true</Hidden>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%s</Command>%s
    </Exec>
  </Actions>
</Task>
`, trigger.String(), commandXML, argsXML)
}

func nextWindowsStartBoundary(sched domain.StructuredSchedule, now time.Time) string {
	loc := now.Location()
	var cand time.Time
	switch sched.Kind {
	case domain.ScheduleKindHourly:
		cand = time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), sched.Minute, 0, 0, loc)
		if !cand.After(now) {
			cand = cand.Add(time.Hour)
		}
	case domain.ScheduleKindDaily:
		cand = time.Date(now.Year(), now.Month(), now.Day(), sched.Hour, sched.Minute, 0, 0, loc)
		if !cand.After(now) {
			cand = cand.AddDate(0, 0, 1)
		}
	case domain.ScheduleKindWeekly:
		daysAhead := (int(sched.Weekday) - int(now.Weekday()) + 7) % 7
		cand = time.Date(now.Year(), now.Month(), now.Day(), sched.Hour, sched.Minute, 0, 0, loc).AddDate(0, 0, daysAhead)
		if !cand.After(now) {
			cand = cand.AddDate(0, 0, 7)
		}
	case domain.ScheduleKindMonthly:
		year, month := now.Year(), now.Month()
		for range 24 {
			day := min(sched.Day, daysInMonth(year, month, loc))
			cand = time.Date(year, month, day, sched.Hour, sched.Minute, 0, 0, loc)
			if cand.After(now) {
				break
			}
			month++
			if month > time.December {
				month = time.January
				year++
			}
		}
	default:
		cand = now.Add(time.Hour).Truncate(time.Minute)
	}
	return cand.Format("2006-01-02T15:04:05")
}

func daysInMonth(year int, month time.Month, loc *time.Location) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, loc).Day()
}

func mustEscapeXMLText(s string) string {
	escaped, err := escapeXMLText(s)
	if err != nil {
		return ""
	}
	return escaped
}

func formatWindowsArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteWindowsArg(arg)
	}
	return strings.Join(quoted, " ")
}

func quoteWindowsArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\n\v\"") {
		return arg
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for i := 0; i < len(arg); i++ {
		switch arg[i] {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, backslashes*2+1))
			b.WriteByte('"')
			backslashes = 0
		default:
			if backslashes > 0 {
				b.WriteString(strings.Repeat(`\`, backslashes))
				backslashes = 0
			}
			b.WriteByte(arg[i])
		}
	}
	if backslashes > 0 {
		b.WriteString(strings.Repeat(`\`, backslashes*2))
	}
	b.WriteByte('"')
	return b.String()
}

//declscope:shared // shared schtasks CSV parser across schedule_render.go, factory_windows.go, and tests
func parseSchtasksKuraNames(csvOutput string) []string {
	r := csv.NewReader(strings.NewReader(csvOutput))
	r.FieldsPerRecord = -1
	var names []string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(rec) == 0 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		if len(name) > len(`\Kura\`) && strings.EqualFold(name[:len(`\Kura\`)], `\Kura\`) {
			names = append(names, name)
		}
	}
	return names
}
