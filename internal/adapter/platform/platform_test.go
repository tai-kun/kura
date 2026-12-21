//declscope:namespace factory

//go:build linux

package platform

import (
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestLinuxMountChecker_MountInfoAndMarkerFile(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	mountDir := filepath.Join(tmp, "backup_drive")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatalf("mkdir mountDir: %v", err)
	}
	mountInfo := filepath.Join(tmp, "mountinfo")
	line := "42 29 8:1 / " + mountDir + " rw,relatime - ext4 /dev/sdb1 rw\n"
	if err := os.WriteFile(mountInfo, []byte(line), 0o644); err != nil {
		t.Fatalf("write mountinfo: %v", err)
	}
	checker := &linuxMountChecker{mountInfoPath: mountInfo}

	// Act
	errMissingMarker := checker.VerifyMounted(context.Background(), mountDir, ".kura-target")
	if err := os.WriteFile(filepath.Join(mountDir, ".kura-target"), []byte("ok"), 0o644); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	errMounted := checker.VerifyMounted(context.Background(), mountDir, ".kura-target")

	// Assert
	if domain.ErrorCode(errMissingMarker) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected unmounted without marker, got %v", errMissingMarker)
	}
	if errMounted != nil {
		t.Fatalf("expected mounted with marker, got %v", errMounted)
	}
}

func TestLinuxMountChecker_RejectsMarkerTraversalAndSymlink(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	mountDir := filepath.Join(tmp, "backup_drive")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatalf("mkdir mountDir: %v", err)
	}
	outsideFile := filepath.Join(tmp, "outside-marker")
	if err := os.WriteFile(outsideFile, []byte("ok"), 0o644); err != nil {
		t.Fatalf("write outsideFile: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(mountDir, "sym-marker")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	mountInfo := filepath.Join(tmp, "mountinfo")
	line := "42 29 8:1 / " + mountDir + " rw,relatime - ext4 /dev/sdb1 rw\n"
	if err := os.WriteFile(mountInfo, []byte(line), 0o644); err != nil {
		t.Fatalf("write mountinfo: %v", err)
	}
	checker := &linuxMountChecker{mountInfoPath: mountInfo}

	// Act
	errTraversal := checker.VerifyMounted(context.Background(), mountDir, "../outside-marker")
	errSymlink := checker.VerifyMounted(context.Background(), mountDir, "sym-marker")

	// Assert
	if domain.ErrorCode(errTraversal) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected unmounted for traversal marker, got %v", errTraversal)
	}
	if domain.ErrorCode(errSymlink) != domain.ErrCodeTargetUnmounted {
		t.Fatalf("expected unmounted for symlink marker, got %v", errSymlink)
	}
}

func TestFlockProcessLocker_PreventsOverlap(t *testing.T) {
	// Arrange
	locker := &flockProcessLocker{lockDir: t.TempDir()}

	// Act
	release, err1 := locker.Acquire(context.Background(), "work:local")
	_, err2 := locker.Acquire(context.Background(), "work:local")
	if release != nil {
		_ = release()
	}
	release3, err3 := locker.Acquire(context.Background(), "work:local")
	if release3 != nil {
		_ = release3()
	}

	// Assert
	if err1 != nil {
		t.Fatalf("first lock failed: %v", err1)
	}
	if domain.ErrorCode(err2) != domain.ErrCodeProcessLocked {
		t.Fatalf("expected overlap rejection %s, got %v", domain.ErrCodeProcessLocked, err2)
	}
	if err3 != nil {
		t.Fatalf("expected lock re-acquisition after release, got %v", err3)
	}
}

func TestRenderSystemdUnits_ContainsPersistentTrue(t *testing.T) {
	// Arrange
	job := domain.ScheduleJob{
		ID:         "backup-work-local",
		OnCalendar: "hourly",
		Command:    []string{"/usr/bin/kura", "run", "--profile", "work", "--target", "local"},
		Persistent: true,
	}

	// Act
	svc, errSvc := renderSystemdService(job)
	tmr, errTmr := renderSystemdTimer(job)

	// Assert
	if errSvc != nil || errTmr != nil {
		t.Fatalf("unexpected error: svc=%v tmr=%v", errSvc, errTmr)
	}
	if !strings.Contains(svc, `ExecStart="/usr/bin/kura" "run"`) {
		t.Fatalf("unexpected service unit: %s", svc)
	}
	if !strings.Contains(tmr, "Persistent=true") || !strings.Contains(tmr, "OnCalendar=hourly") {
		t.Fatalf("unexpected timer unit: %s", tmr)
	}
}

func TestRenderSystemdUnits_EscapesPercentAndRejectsNewlines(t *testing.T) {
	// Arrange
	jobPercent := domain.ScheduleJob{
		ID:         "job%h",
		OnCalendar: "hourly",
		Command:    []string{"/usr/bin/kura", "--path", "/tmp/%u/data"},
		Persistent: true,
	}
	jobInject := domain.ScheduleJob{
		ID:         "backup",
		OnCalendar: "hourly\n[Service]\nExecStart=/bin/sh",
		Command:    []string{"/usr/bin/kura"},
	}

	// Act
	svc, errSvc := renderSystemdService(jobPercent)
	_, errInject := renderSystemdTimer(jobInject)

	// Assert
	if errSvc != nil {
		t.Fatalf("unexpected error for percent escape: %v", errSvc)
	}
	if !strings.Contains(svc, "job%%h") || !strings.Contains(svc, "/tmp/%%u/data") {
		t.Fatalf("expected %% to be escaped to %%%%, got: %s", svc)
	}
	if errInject == nil {
		t.Fatalf("expected error for newline injection in OnCalendar")
	}
}

func TestRenderLaunchdPlist_StructuredAndFallback(t *testing.T) {
	// Arrange
	cases := []struct {
		name     string
		calendar string
		want     []string
		notWant  []string
		wantErr  bool
	}{
		{
			name:     "hourly with minute",
			calendar: "*-*-* *:15:00",
			want:     []string{"<key>StartCalendarInterval</key>", "<key>Minute</key>", "<integer>15</integer>"},
			notWant:  []string{"<key>StartInterval</key>", "<key>Hour</key>"},
		},
		{
			name:     "daily with time",
			calendar: "daily 03:30",
			want:     []string{"<key>StartCalendarInterval</key>", "<key>Hour</key>", "<integer>3</integer>", "<key>Minute</key>", "<integer>30</integer>"},
			notWant:  []string{"<key>StartInterval</key>", "<key>Weekday</key>"},
		},
		{
			name:     "weekly",
			calendar: "Sun *-*-* 03:00:00",
			want:     []string{"<key>StartCalendarInterval</key>", "<key>Weekday</key>", "<integer>0</integer>", "<key>Hour</key>", "<integer>3</integer>", "<key>Minute</key>", "<integer>0</integer>"},
			notWant:  []string{"<key>StartInterval</key>"},
		},
		{
			name:     "monthly",
			calendar: "*-*-15 04:30:00",
			want:     []string{"<key>StartCalendarInterval</key>", "<key>Day</key>", "<integer>15</integer>", "<key>Hour</key>", "<integer>4</integer>", "<key>Minute</key>", "<integer>30</integer>"},
			notWant:  []string{"<key>StartInterval</key>"},
		},
		{
			name:     "unsupported custom expression returns error",
			calendar: "Mon..Fri *-*-* 09:00:00",
			wantErr:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := domain.ScheduleJob{
				ID:         "backup-work-local",
				OnCalendar: tc.calendar,
				Command:    []string{"/Applications/Kura.app/Contents/MacOS/kura", "run", "--profile", "work&1"},
				Persistent: true,
			}

			// Act
			plist, err := RenderLaunchdPlist("app.kura.backup.work", job)

			// Assert
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for unsupported schedule %q, got plist:\n%s", tc.calendar, plist)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var parsed any
			if err := xml.Unmarshal([]byte(plist), &parsed); err != nil {
				t.Fatalf("rendered plist is not valid XML: %v\n%s", err, plist)
			}
			if !strings.Contains(plist, "<string>work&amp;1</string>") {
				t.Fatalf("expected XML-escaped argument, got:\n%s", plist)
			}
			for _, w := range tc.want {
				if !strings.Contains(plist, w) {
					t.Fatalf("expected plist to contain %q, got:\n%s", w, plist)
				}
			}
			for _, nw := range tc.notWant {
				if strings.Contains(plist, nw) {
					t.Fatalf("expected plist not to contain %q, got:\n%s", nw, plist)
				}
			}
		})
	}
}

func TestRenderWindowsTaskXML_AllSchedulesAndEscaping(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 7, 14, 20, 0, 0, time.UTC)
	cases := []struct {
		name     string
		calendar string
		want     []string
		order    []string
	}{
		{
			name:     "hourly",
			calendar: "*-*-* *:15:00",
			want:     []string{"<CalendarTrigger>", "<Interval>PT1H</Interval>", "<Duration>P1D</Duration>", "<StartBoundary>2026-12-07T15:15:00</StartBoundary>", "<StartWhenAvailable>true</StartWhenAvailable>"},
			order:    []string{"<Enabled>true</Enabled>", "<StartBoundary>", "<Repetition>", "<ScheduleByDay>"},
		},
		{
			name:     "daily",
			calendar: "daily 03:30",
			want:     []string{"<CalendarTrigger>", "<StartBoundary>2026-12-08T03:30:00</StartBoundary>", "<ScheduleByDay>", "<DaysInterval>1</DaysInterval>", "<StartWhenAvailable>true</StartWhenAvailable>"},
			order:    []string{"<Enabled>true</Enabled>", "<StartBoundary>", "<ScheduleByDay>"},
		},
		{
			name:     "weekly",
			calendar: "Sun *-*-* 03:00:00",
			want:     []string{"<CalendarTrigger>", "<StartBoundary>2026-12-13T03:00:00</StartBoundary>", "<ScheduleByWeek>", "<Sunday />", "<WeeksInterval>1</WeeksInterval>"},
			order:    []string{"<Enabled>true</Enabled>", "<StartBoundary>", "<ScheduleByWeek>"},
		},
		{
			name:     "monthly",
			calendar: "*-*-15 04:30:00",
			want:     []string{"<CalendarTrigger>", "<StartBoundary>2026-12-15T04:30:00</StartBoundary>", "<ScheduleByMonth>", "<Day>15</Day>", "<January />", "<December />"},
			order:    []string{"<Enabled>true</Enabled>", "<StartBoundary>", "<ScheduleByMonth>"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := domain.ScheduleJob{
				ID:         "backup-work-local",
				OnCalendar: tc.calendar,
				Command:    []string{`C:\Program Files\Kura\kura.exe`, "run", "--profile", "work&<1>", "--note", "my backup"},
				Persistent: true,
			}

			// Act
			doc, err := RenderWindowsTaskXMLAt(job, now)

			// Assert
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var parsed any
			if err := xml.Unmarshal([]byte(doc), &parsed); err != nil {
				t.Fatalf("rendered Windows Task XML is not valid XML: %v\n%s", err, doc)
			}
			if !strings.Contains(doc, "work&amp;&lt;1&gt;") {
				t.Fatalf("expected XML-escaped arguments, got:\n%s", doc)
			}
			if !strings.Contains(doc, `&#34;my backup&#34;`) {
				t.Fatalf("expected quoted spaced argument in XML, got:\n%s", doc)
			}
			for _, w := range tc.want {
				if !strings.Contains(doc, w) {
					t.Fatalf("expected Windows Task XML to contain %q, got:\n%s", w, doc)
				}
			}
			prevIdx := -1
			for _, elem := range tc.order {
				idx := strings.Index(doc, elem)
				if idx <= prevIdx {
					t.Fatalf("expected element %q after index %d in CalendarTrigger sequence, got %d\n%s", elem, prevIdx, idx, doc)
				}
				prevIdx = idx
			}
		})
	}
}

func TestRenderSystemdTimer_NormalizesStructuredSchedules(t *testing.T) {
	// Arrange
	cases := []struct {
		raw  string
		want string
	}{
		{raw: "daily 03:30", want: "OnCalendar=*-*-* 03:30:00"},
		{raw: "weekly Sun 03:00", want: "OnCalendar=Sun *-*-* 03:00:00"},
		{raw: "*-*-* *:15", want: "OnCalendar=*-*-* *:15:00"},
		{raw: "hourly", want: "OnCalendar=hourly"},
		{raw: "Mon..Fri *-*-* 09:00:00", want: "OnCalendar=Mon..Fri *-*-* 09:00:00"},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			// Act
			tmr, err := renderSystemdTimer(domain.ScheduleJob{ID: "job1", OnCalendar: tc.raw, Persistent: true})

			// Assert
			if err != nil {
				t.Fatalf("renderSystemdTimer(%q): %v", tc.raw, err)
			}
			if !strings.Contains(tmr, tc.want) {
				t.Fatalf("expected %q in timer unit, got:\n%s", tc.want, tmr)
			}
		})
	}
}

func TestSystemdScheduler_SyncStampLifecycleAndSafety(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	unitDir := filepath.Join(tmp, "units")
	stampDir := filepath.Join(tmp, "stamps")
	logFile := filepath.Join(tmp, "systemctl.log")
	stateFile := filepath.Join(tmp, "systemctl.state")
	stubBin := filepath.Join(tmp, "systemctl")

	script := "#!/bin/sh\n" +
		"echo \"$*\" >> " + logFile + "\n" +
		"if [ \"$2\" = \"is-enabled\" ]; then\n" +
		"  unit=\"$4\"\n" +
		"  if [ -f " + stateFile + " ]; then\n" +
		"    line=$(grep \"^${unit}=\" " + stateFile + " | tail -n 1)\n" +
		"    val=${line#*=}\n" +
		"    if [ \"$val\" = \"error\" ]; then exit 1; fi\n" +
		"    if [ -n \"$val\" ]; then echo \"$val\"; [ \"$val\" = \"enabled\" ] || [ \"$val\" = \"enabled-runtime\" ]; exit $?; fi\n" +
		"  fi\n" +
		"  echo disabled\n" +
		"  exit 1\n" +
		"fi\n" +
		"exit 0\n"
	if err := os.WriteFile(stubBin, []byte(script), 0o700); err != nil {
		t.Fatalf("write stub systemctl: %v", err)
	}

	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	sched := &systemdScheduler{
		unitDir:       unitDir,
		timerStampDir: stampDir,
		nowFn:         func() time.Time { return now },
		systemctlBin:  stubBin,
	}

	localJob := domain.ScheduleJob{ID: "backup-work-local", OnCalendar: "hourly", Command: []string{"/usr/bin/kura", "run"}, Persistent: true}
	gdriveJob := domain.ScheduleJob{ID: "backup-work-gdrive", OnCalendar: "daily 03:30", Command: []string{"/usr/bin/kura", "run"}, Persistent: true}

	// Act 1: initial creation seeds stamp before enable --now
	if err := sched.Sync(context.Background(), []domain.ScheduleJob{localJob}); err != nil {
		t.Fatalf("initial Sync: %v", err)
	}
	localStamp := filepath.Join(stampDir, "stamp-kura-backup-work-local.timer")
	info1, err := os.Stat(localStamp)
	if err != nil {
		t.Fatalf("expected initial stamp file created: %v", err)
	}
	if !info1.ModTime().Equal(now) {
		t.Fatalf("expected stamp mtime %v, got %v", now, info1.ModTime())
	}

	// Act 2: mark local timer enabled-runtime and add gdrive timer; local stamp must not be overwritten and local timer not restarted
	if err := os.WriteFile(stateFile, []byte("kura-backup-work-local.timer=enabled-runtime\n"), 0o600); err != nil {
		t.Fatalf("write state: %v", err)
	}
	_ = os.WriteFile(logFile, nil, 0o600)
	now2 := now.Add(2 * time.Hour)
	now = now2
	if err := sched.Sync(context.Background(), []domain.ScheduleJob{localJob, gdriveJob}); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	info2, err := os.Stat(localStamp)
	if err != nil || !info2.ModTime().Equal(info1.ModTime()) {
		t.Fatalf("expected existing enabled-runtime stamp preserved, got mtime=%v err=%v", info2.ModTime(), err)
	}
	gdriveStamp := filepath.Join(stampDir, "stamp-kura-backup-work-gdrive.timer")
	gInfo, err := os.Stat(gdriveStamp)
	if err != nil || !gInfo.ModTime().Equal(now2) {
		t.Fatalf("expected new gdrive stamp seeded at %v, got mtime=%v err=%v", now2, gInfo.ModTime(), err)
	}
	log2, _ := os.ReadFile(logFile)
	if strings.Contains(string(log2), "restart -- kura-backup-work-local.timer") || strings.Contains(string(log2), "enable --now -- kura-backup-work-local.timer") {
		t.Fatalf("expected unchanged enabled-runtime local timer not restarted/re-enabled, log:\n%s", string(log2))
	}

	// Act 3: transient is-enabled error must not overwrite existing stamp
	if err := os.WriteFile(stateFile, []byte("kura-backup-work-local.timer=error\nkura-backup-work-gdrive.timer=enabled\n"), 0o600); err != nil {
		t.Fatalf("write state: %v", err)
	}
	now = now.Add(3 * time.Hour)
	if err := sched.Sync(context.Background(), []domain.ScheduleJob{localJob, gdriveJob}); err != nil {
		t.Fatalf("third Sync: %v", err)
	}
	info3, err := os.Stat(localStamp)
	if err != nil || !info3.ModTime().Equal(info1.ModTime()) {
		t.Fatalf("expected transient is-enabled error not to overwrite existing stamp, got %v", info3.ModTime())
	}

	// Act 4: removing gdrive job deletes its stamp; re-enabling later re-seeds it
	if err := sched.Sync(context.Background(), []domain.ScheduleJob{localJob}); err != nil {
		t.Fatalf("fourth Sync: %v", err)
	}
	if _, err := os.Stat(gdriveStamp); !os.IsNotExist(err) {
		t.Fatalf("expected removed timer stamp deleted, got err=%v", err)
	}

	// Act 5: explicitly disabled timer re-seeds stamp on re-enable
	if err := os.WriteFile(stateFile, []byte("kura-backup-work-local.timer=disabled\n"), 0o600); err != nil {
		t.Fatalf("write state: %v", err)
	}
	now5 := now.Add(time.Hour)
	now = now5
	if err := sched.Sync(context.Background(), []domain.ScheduleJob{localJob}); err != nil {
		t.Fatalf("fifth Sync: %v", err)
	}
	info5, err := os.Stat(localStamp)
	if err != nil || !info5.ModTime().Equal(now5) {
		t.Fatalf("expected disabled->enabled timer to re-seed stamp at %v, got %v err=%v", now5, info5.ModTime(), err)
	}
}

func TestParseSchtasksKuraNames_FiltersOnlyKuraTasks(t *testing.T) {
	// Arrange
	csvOut := `"\Kura\backup-work-local","2026/12/07 03:00:00","Ready"
"\Microsoft\Windows\UpdateOrchestrator\Schedule Scan","N/A","Ready"
"\kura\prune-work-local","2026/12/13 03:00:00","Ready"
`

	// Act
	names := parseSchtasksKuraNames(csvOut)

	// Assert
	if len(names) != 2 || names[0] != `\Kura\backup-work-local` || names[1] != `\kura\prune-work-local` {
		t.Fatalf("unexpected parsed Kura task names: %v", names)
	}
}

func TestSystemdScheduler_TimerChangeRefreshesStampWhileServiceOnlyPreservesStamp(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	unitDir := filepath.Join(tmp, "units")
	stampDir := filepath.Join(tmp, "stamps")
	logFile := filepath.Join(tmp, "systemctl.log")
	stubBin := filepath.Join(tmp, "systemctl")

	script := "#!/bin/sh\n" +
		"echo \"$*\" >> " + logFile + "\n" +
		"if [ \"$2\" = \"is-enabled\" ]; then\n" +
		"  echo enabled\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 0\n"
	if err := os.WriteFile(stubBin, []byte(script), 0o700); err != nil {
		t.Fatalf("write stub systemctl: %v", err)
	}

	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	now := t0
	sched := &systemdScheduler{
		unitDir:       unitDir,
		timerStampDir: stampDir,
		nowFn:         func() time.Time { return now },
		systemctlBin:  stubBin,
	}
	job := domain.ScheduleJob{ID: "backup-work-local", OnCalendar: "hourly", Command: []string{"/usr/bin/kura", "run"}, Persistent: true}
	if err := sched.Sync(context.Background(), []domain.ScheduleJob{job}); err != nil {
		t.Fatalf("initial Sync: %v", err)
	}
	stampPath := filepath.Join(stampDir, "stamp-kura-backup-work-local.timer")

	// Act 1: changing only the .service command must NOT refresh the existing timer stamp
	now = t0.Add(2 * time.Hour)
	serviceUpdated := job
	serviceUpdated.Command = []string{"/usr/local/bin/kura", "run"}
	if err := sched.Sync(context.Background(), []domain.ScheduleJob{serviceUpdated}); err != nil {
		t.Fatalf("service-only Sync: %v", err)
	}
	infoSvcOnly, err := os.Stat(stampPath)

	// Act 2: changing the .timer schedule MUST refresh the stamp to current time before restart
	t2 := t0.Add(4 * time.Hour)
	now = t2
	timerUpdated := serviceUpdated
	timerUpdated.OnCalendar = "daily 03:30"
	if err := sched.Sync(context.Background(), []domain.ScheduleJob{timerUpdated}); err != nil {
		t.Fatalf("timer-change Sync: %v", err)
	}
	infoTimerChanged, err2 := os.Stat(stampPath)

	// Assert
	if err != nil || !infoSvcOnly.ModTime().Equal(t0) {
		t.Fatalf("expected service-only change to preserve original stamp %v, got %v err=%v", t0, infoSvcOnly.ModTime(), err)
	}
	if err2 != nil || !infoTimerChanged.ModTime().Equal(t2) {
		t.Fatalf("expected timer schedule change to refresh stamp to %v before restart, got %v err=%v", t2, infoTimerChanged.ModTime(), err2)
	}
}
