//declscope:namespace restic

package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func TestParseRcloneVersionPQTLS(t *testing.T) {
	// Arrange
	outModern := "rclone v1.72.1\n- os/type: linux\n- go/version: go1.25.1\n"
	outLegacy := "rclone v1.60.1-DEV\n- go/version: go1.19.8\n"

	// Act
	ver1, go1, pq1 := ParseRcloneVersion(outModern, "")
	_, _, pqDisabled := ParseRcloneVersion(outModern, "tlsmlkem=0")
	ver2, go2, pq2 := ParseRcloneVersion(outLegacy, "")

	// Assert
	if ver1 != "v1.72.1" || go1 != "go1.25.1" || !pq1 {
		t.Fatalf("expected PQ-TLS ready for go1.25.1, got ver=%q go=%q pq=%v", ver1, go1, pq1)
	}
	if pqDisabled {
		t.Fatalf("expected PQ-TLS disabled when GODEBUG=tlsmlkem=0")
	}
	if ver2 != "v1.60.1-DEV" || go2 != "go1.19.8" || pq2 {
		t.Fatalf("expected PQ-TLS false for go1.19.8, got ver=%q go=%q pq=%v", ver2, go2, pq2)
	}
}

func TestParseBackupNDJSONAndErrorClassification(t *testing.T) {
	// Arrange
	statusLine := `{"message_type":"status","percent_done":0.5,"total_bytes":1000,"bytes_done":500,"seconds_elapsed":10,"current_files":["/a/b.txt"]}`
	summaryLine := `{"message_type":"summary","files_new":3,"files_changed":1,"files_unmodified":2,"data_added":512,"total_bytes_processed":1000,"snapshot_id":"abc12345"}`

	// Act
	ev1, err1 := parseBackupNDJSONLine(statusLine)
	ev2, err2 := parseBackupNDJSONLine(summaryLine)
	lockErr := classifyResticError(nil, 11, "repository is already locked", os.ErrExist)
	netErr := classifyResticError(nil, 1, "HTTP 429 Too Many Requests", os.ErrDeadlineExceeded)

	// Assert
	if err1 != nil || ev1.kind != backupEventStatus || ev1.progress.Percent != 50 || ev1.progress.SpeedBps != 50 {
		t.Fatalf("unexpected status parse: %+v (err=%v)", ev1, err1)
	}
	if err2 != nil || ev2.kind != backupEventSummary || ev2.summary.SnapshotID != "abc12345" || ev2.summary.FilesNew != 3 {
		t.Fatalf("unexpected summary parse: %+v (err=%v)", ev2, err2)
	}
	if domain.ErrorCode(lockErr) != domain.ErrCodeEngineRepoLocked {
		t.Fatalf("expected repo locked code, got %v", lockErr)
	}
	if domain.ErrorCode(netErr) != domain.ErrCodeRateLimited {
		t.Fatalf("expected rate limited code for HTTP 429, got %v", netErr)
	}
}

func TestWriteGDriveRemoteIsolatedPermissions(t *testing.T) {
	// Arrange
	cfgPath := filepath.Join(t.TempDir(), "kura", "rclone.conf")

	// Act
	if err := WriteGDriveRemote(cfgPath, "kura-gdrive", `{"access_token":"tok"}`, "cid", "csec"); err != nil {
		t.Fatalf("WriteGDriveRemote failed: %v", err)
	}
	info, err := os.Stat(cfgPath)

	// Assert
	if err != nil {
		t.Fatalf("stat rclone.conf: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}
}

func TestResticEngine_EndToEnd(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic binary not available")
	}

	// Arrange
	ctx := context.Background()
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "repo")
	srcDir := filepath.Join(tmp, "src")
	restoreDir := filepath.Join(tmp, "restored")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	fileA := filepath.Join(srcDir, "alpha.txt")
	if err := os.WriteFile(fileA, []byte("version-1"), 0o644); err != nil {
		t.Fatalf("write alpha.txt: %v", err)
	}

	eng := NewResticEngine("restic")
	spec := port.RepoSpec{URI: repoDir}
	passCmd := []string{"echo", "kura-integration-test-password"}

	// Act: init -> backup 1 -> modify -> backup 2 -> snapshots -> ls -> diff -> restore -> forget --dry-run -> prune -> check
	if err := eng.Init(ctx, spec, passCmd); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	b1, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{fileA},
		Tags:        []string{"profile:test"},
	}, nil)
	if err != nil || b1.SnapshotID == "" {
		t.Fatalf("Backup 1 failed: %+v err=%v", b1, err)
	}

	fileB := filepath.Join(srcDir, "beta.txt")
	if err := os.WriteFile(fileA, []byte("version-2-updated"), 0o644); err != nil {
		t.Fatalf("update alpha.txt: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("new-file"), 0o644); err != nil {
		t.Fatalf("write beta.txt: %v", err)
	}

	b2, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{fileA, fileB},
		Tags:        []string{"profile:test"},
	}, nil)
	if err != nil || b2.SnapshotID == "" {
		t.Fatalf("Backup 2 failed: %+v err=%v", b2, err)
	}

	snaps, err := eng.Snapshots(ctx, spec, passCmd, []string{"profile:test"})
	if err != nil || len(snaps) != 2 {
		t.Fatalf("Snapshots failed: len=%d err=%v", len(snaps), err)
	}

	files, err := eng.ListFiles(ctx, spec, passCmd, b2.SnapshotID)
	if err != nil || len(files) == 0 {
		t.Fatalf("ListFiles failed: len=%d err=%v", len(files), err)
	}

	diffs, err := eng.Diff(ctx, spec, passCmd, b1.SnapshotID, b2.SnapshotID)
	if err != nil || len(diffs) == 0 {
		t.Fatalf("Diff failed: diffs=%+v err=%v", diffs, err)
	}

	if err := eng.Restore(ctx, spec, domain.RestoreRequest{
		PasswordCmd: passCmd,
		SnapshotID:  b2.SnapshotID,
		TargetDir:   restoreDir,
	}, nil); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	forgetRes, err := eng.Forget(ctx, spec, domain.ForgetRequest{
		PasswordCmd: passCmd,
		Tags:        []string{"profile:test"},
		Retention: domain.RetentionConfig{
			GroupBy:      "tags",
			KeepLast:     1,
			MinKeepGuard: 1,
		},
		DryRun: true,
	})
	if err != nil || len(forgetRes.KeptSnapshots) != 1 || len(forgetRes.RemovedSnapshots) != 1 {
		t.Fatalf("Forget dry-run unexpected: %+v err=%v", forgetRes, err)
	}

	if err := eng.Prune(ctx, spec, passCmd); err != nil {
		t.Fatalf("Prune failed: %v", err)
	}

	chk, err := eng.Check(ctx, spec, domain.CheckRequest{
		PasswordCmd:    passCmd,
		ReadDataSubset: "1/1",
	})

	// Assert
	if err != nil || !chk.Passed {
		t.Fatalf("Check failed: %+v err=%v", chk, err)
	}
}

func TestBuildResticEnv_MinimizesBlastRadius(t *testing.T) {
	// Arrange
	t.Setenv("AWS_SECRET_ACCESS_KEY", "should-never-leak")
	t.Setenv("GITHUB_TOKEN", "ghp_secret_leak")
	spec := port.RepoSpec{
		URI: "/mnt/backup/repo",
		Env: map[string]string{"RCLONE_CONFIG": "/home/u/.config/kura/rclone.conf"},
	}

	// Act
	env := buildResticEnv(spec)

	// Assert (guard against vacuously true empty slice)
	if len(env) == 0 {
		t.Fatalf("expected non-empty env slice")
	}
	foundRepo := false
	for _, kv := range env {
		if kv == "RESTIC_REPOSITORY=/mnt/backup/repo" {
			foundRepo = true
		}
		if kv == "AWS_SECRET_ACCESS_KEY=should-never-leak" || kv == "GITHUB_TOKEN=ghp_secret_leak" {
			t.Fatalf("unrelated host secret leaked into restic subprocess: %s", kv)
		}
	}
	if !foundRepo {
		t.Fatalf("expected RESTIC_REPOSITORY in sanitized env")
	}
}

func TestParseRcloneVersion_GoDebugLastWinsAndTLS13(t *testing.T) {
	// Arrange
	out := "rclone v1.73.0\n- go/version: go1.26.2\n"

	// Act
	_, _, pqReenabled := ParseRcloneVersion(out, "tlsmlkem=0,tlsmlkem=1")
	_, _, pqTLS13Off := ParseRcloneVersion(out, "tls13=0")
	_, _, pqSecpOff := ParseRcloneVersion(out, "tlssecpmlkem=0")

	// Assert
	if !pqReenabled {
		t.Fatalf("expected last-wins tlsmlkem=1 to keep PQ-TLS enabled")
	}
	if pqTLS13Off {
		t.Fatalf("expected tls13=0 to disable PQ-TLS")
	}
	if pqSecpOff {
		t.Fatalf("expected tlssecpmlkem=0 to disable PQ-TLS")
	}
}

func TestResticEngine_RejectsInjectedIDsAndNulPaths(t *testing.T) {
	// Arrange
	eng := NewResticEngine("restic")
	spec := port.RepoSpec{URI: "/tmp/repo"}
	passCmd := []string{"echo", "pw"}

	// Act
	_, errList := eng.ListFiles(context.Background(), spec, passCmd, "--password-command=evil")
	_, errDiff := eng.Diff(context.Background(), spec, passCmd, "abc12345", "-o")
	errRestore := eng.Restore(context.Background(), spec, domain.RestoreRequest{
		PasswordCmd: passCmd,
		SnapshotID:  "-r",
		TargetDir:   t.TempDir(),
	}, nil)
	_, errForget := eng.Forget(context.Background(), spec, domain.ForgetRequest{
		PasswordCmd: passCmd,
		Retention:   domain.RetentionConfig{GroupBy: "host,--evil"},
	})
	_, _, errNul := writeFilesList(t.TempDir(), []string{"/tmp/a\x00b"})

	// Assert
	if domain.ErrorCode(errList) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for bad ListFiles snapshotID, got %v", errList)
	}
	if domain.ErrorCode(errDiff) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for bad Diff toID, got %v", errDiff)
	}
	if domain.ErrorCode(errRestore) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for bad Restore snapshotID, got %v", errRestore)
	}
	if domain.ErrorCode(errForget) != domain.ErrCodeInvalidConfig {
		t.Fatalf("expected invalid config for bad Forget group_by, got %v", errForget)
	}
	if errNul == nil {
		t.Fatalf("expected error for NUL byte in file list")
	}
}

func TestShellQuoteJoinForOS(t *testing.T) {
	// Arrange
	parts := []string{`C:\Program Files\Kura\kura.exe`, "password-helper", "--key", "kura:profile:work:local"}

	// Act
	win := shellQuoteJoinForOS(parts, "windows")
	unix := shellQuoteJoinForOS([]string{"/opt/kura app/kura", "it's"}, "linux")

	// Assert
	if win != `"C:\Program Files\Kura\kura.exe" password-helper --key kura:profile:work:local` {
		t.Fatalf("unexpected windows quoting: %s", win)
	}
	if unix != `'/opt/kura app/kura' "it's"` {
		t.Fatalf("unexpected unix quoting: %s", unix)
	}
}

func TestWriteGDriveRemote_ValidatesRemoteNameAndJSON(t *testing.T) {
	// Arrange
	cfgPath := filepath.Join(t.TempDir(), "rclone.conf")

	// Act
	errBadRemote := WriteGDriveRemote(cfgPath, "bad:remote", `{"access_token":"tok"}`, "", "")
	errBadJSON := WriteGDriveRemote(cfgPath, "kura-gdrive", `{invalid`, "", "")

	// Assert
	if errBadRemote == nil {
		t.Fatalf("expected error for invalid remote name")
	}
	if errBadJSON == nil {
		t.Fatalf("expected error for invalid token JSON")
	}
}

func TestResticEngine_AllowsDirectResticPasswordWithoutPasswordCmd(t *testing.T) {
	// Arrange
	eng := NewResticEngine("restic")
	spec := port.RepoSpec{
		URI: "/tmp/repo",
		Env: map[string]string{"RESTIC_PASSWORD": "direct-init-password"},
	}

	// Act
	args, err := eng.commandArgs(spec, nil, "init", "--json")

	// Assert
	if err != nil {
		t.Fatalf("expected direct RESTIC_PASSWORD to succeed without passwordCmd, got %v", err)
	}
	for _, a := range args {
		if a == "--password-command=" {
			t.Fatalf("unexpected empty --password-command flag: %v", args)
		}
	}
}

func TestParseRcloneVersion_PropertyBasedGoDebugLastWinsAndTLS13(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(12, 2026))
	keys := []string{"tls13", "tlsmlkem", "tlssecpmlkem", "http2debug", "x509sha1"}
	vals := []string{"0", "1"}
	var totalChecked, tls13OffCases, reenableCases int

	// Act & Assert
	for range 500 {
		minor := 20 + rng.IntN(8)
		out := fmt.Sprintf("rclone v1.73.0\n- os/type: linux\n- go/version: go1.%d.1\n", minor)

		nEntries := 1 + rng.IntN(8)
		parts := make([]string, 0, nEntries)
		last := make(map[string]string)
		hadDisabled := make(map[string]bool)

		for range nEntries {
			k := keys[rng.IntN(len(keys))]
			v := vals[rng.IntN(len(vals))]
			if v == "0" {
				hadDisabled[k] = true
			}
			last[k] = v
			if rng.IntN(3) == 0 {
				parts = append(parts, " "+k+" = "+v+" ")
			} else {
				parts = append(parts, k+"="+v)
			}
		}
		godebug := strings.Join(parts, ",")

		_, _, gotPQ := ParseRcloneVersion(out, godebug)
		wantDisabled := last["tls13"] == "0" || last["tlsmlkem"] == "0" || last["tlssecpmlkem"] == "0"
		wantPQ := minor >= 24 && !wantDisabled

		totalChecked++
		if last["tls13"] == "0" {
			tls13OffCases++
		}
		if minor >= 24 && !wantDisabled && (hadDisabled["tls13"] || hadDisabled["tlsmlkem"] || hadDisabled["tlssecpmlkem"]) {
			reenableCases++
		}
		if gotPQ != wantPQ {
			t.Fatalf("minor=%d godebug=%q: got pq=%v, want %v", minor, godebug, gotPQ, wantPQ)
		}
	}

	if totalChecked < 300 || tls13OffCases < 30 || reenableCases < 20 {
		t.Fatalf("insufficient PBT coverage: total=%d tls13Off=%d reenable=%d", totalChecked, tls13OffCases, reenableCases)
	}
}

func parsePOSIXSingleQuoted(cmd string) ([]string, error) {
	var args []string
	i := 0
	for i < len(cmd) {
		for i < len(cmd) && cmd[i] == ' ' {
			i++
		}
		if i >= len(cmd) {
			break
		}
		var b strings.Builder
		for i < len(cmd) && cmd[i] != ' ' {
			switch cmd[i] {
			case '\'':
				i++
				for i < len(cmd) && cmd[i] != '\'' {
					b.WriteByte(cmd[i])
					i++
				}
				if i >= len(cmd) {
					return nil, fmt.Errorf("unterminated single quote")
				}
				i++
			case '"':
				i++
				for i < len(cmd) && cmd[i] != '"' {
					if cmd[i] == '\\' && i+1 < len(cmd) && (cmd[i+1] == '\\' || cmd[i+1] == '"') {
						b.WriteByte(cmd[i+1])
						i += 2
						continue
					}
					b.WriteByte(cmd[i])
					i++
				}
				if i >= len(cmd) {
					return nil, fmt.Errorf("unterminated double quote")
				}
				i++
			case '\\':
				if i+1 >= len(cmd) {
					return nil, fmt.Errorf("dangling backslash")
				}
				b.WriteByte(cmd[i+1])
				i += 2
			default:
				b.WriteByte(cmd[i])
				i++
			}
		}
		args = append(args, b.String())
	}
	return args, nil
}

func parseWindowsCommandLine(cmd string) []string {
	var args []string
	i := 0
	n := len(cmd)
	for i < n {
		for i < n && (cmd[i] == ' ' || cmd[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		var b strings.Builder
		inQuotes := false
		for i < n {
			if !inQuotes && (cmd[i] == ' ' || cmd[i] == '\t') {
				break
			}
			if cmd[i] == '\\' {
				bs := 0
				for i < n && cmd[i] == '\\' {
					bs++
					i++
				}
				if i < n && cmd[i] == '"' {
					for range bs / 2 {
						b.WriteByte('\\')
					}
					if bs%2 == 1 {
						b.WriteByte('"')
						i++
					} else {
						inQuotes = !inQuotes
						i++
					}
				} else {
					for range bs {
						b.WriteByte('\\')
					}
				}
				continue
			}
			if cmd[i] == '"' {
				inQuotes = !inQuotes
				i++
				continue
			}
			b.WriteByte(cmd[i])
			i++
		}
		args = append(args, b.String())
	}
	return args
}

func TestShellQuoteJoinForOS_PropertyBasedRoundTrip(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(12, 777))
	frags := []string{
		"", "plain", "a b", "it's", `say "hi"`, `C:\Program Files\Kura\`,
		`\\server\share\`, `foo\"bar`, `trail\`, `a\\b\"c`, "$(whoami)",
		"`id`", "semi;colon", "pipe|cmd", "日本語 パス", "--flag=val",
	}
	var unixChecked, winChecked, backslashQuoteCases int

	// Act & Assert
	for range 200 {
		nParts := 1 + rng.IntN(5)
		parts := make([]string, nParts)
		for i := range nParts {
			nFrags := 1 + rng.IntN(3)
			var b strings.Builder
			for range nFrags {
				b.WriteString(frags[rng.IntN(len(frags))])
			}
			parts[i] = b.String()
			if strings.Contains(parts[i], `\`) && strings.Contains(parts[i], `"`) {
				backslashQuoteCases++
			}
		}

		unixCmd := shellQuoteJoinForOS(parts, "linux")
		gotUnix, err := parsePOSIXSingleQuoted(unixCmd)
		if err != nil {
			t.Fatalf("parsePOSIXSingleQuoted(%q) failed: %v (orig=%q)", unixCmd, err, parts)
		}
		if !slices.Equal(gotUnix, parts) {
			t.Fatalf("unix round-trip mismatch: got=%q want=%q (cmd=%q)", gotUnix, parts, unixCmd)
		}
		unixChecked++

		winCmd := shellQuoteJoinForOS(parts, "windows")
		gotWin := parseWindowsCommandLine(winCmd)
		if !slices.Equal(gotWin, parts) {
			t.Fatalf("windows round-trip mismatch: got=%q want=%q (cmd=%q)", gotWin, parts, winCmd)
		}
		winChecked++
	}

	if unixChecked < 200 || winChecked < 200 || backslashQuoteCases < 30 {
		t.Fatalf("insufficient PBT coverage: unix=%d win=%d bsQuote=%d", unixChecked, winChecked, backslashQuoteCases)
	}
}

func TestParseNDJSON_FastPathAndFallbackEquivalence(t *testing.T) {
	// Arrange
	lsData := []byte(strings.Join([]string{
		`{"struct_type":"snapshot","id":"0123456789abcdef"}`,
		`{"struct_type":"node","name":"plain.txt","type":"file","path":"/a/plain.txt","size":42,"mtime":"2026-01-15T10:20:30Z","mode":420}`,
		`{"message_type":"node","name":"esc\"quote.txt","type":"file","path":"/a/esc\"quote.txt","size":99,"mtime":"2026-01-15T10:20:30.123456+09:00","mode":420}`,
		`{"struct_type":"node","name":"dir1","type":"dir","path":"/a/dir1","size":0,"mtime":"2026-01-15T10:20:30Z","mode":493}`,
		`not valid json`,
	}, "\n"))
	diffData := []byte(strings.Join([]string{
		`{"message_type":"change","path":"/a/added.txt","modifier":"+","size_diff":128}`,
		`{"message_type":"change","path":"/a/esc\"mod.txt","modifier":"M","size_diff":-64}`,
		`{"message_type":"statistics","source_snapshot":"aaa","target_snapshot":"bbb"}`,
	}, "\n"))

	// Act
	files := parseListFilesNDJSON(lsData)
	diffs := parseDiffJSON(diffData)

	// Assert
	if len(files) != 3 {
		t.Fatalf("parseListFilesNDJSON: len=%d", len(files))
	}
	if files[0].Name != "plain.txt" || files[0].Size != 42 || files[1].Name != `esc"quote.txt` || files[2].Type != "dir" {
		t.Fatalf("unexpected files: %+v", files)
	}
	if len(diffs) != 2 {
		t.Fatalf("parseDiffJSON: len=%d", len(diffs))
	}
	if diffs[0].Modifier != "+" || diffs[0].SizeDiff != 128 || diffs[1].Path != `/a/esc"mod.txt` || diffs[1].SizeDiff != -64 {
		t.Fatalf("unexpected diffs: %+v", diffs)
	}
}

func TestListGDriveRemotes(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "rclone.conf")

	// Act & Assert: missing config returns empty slice
	got, err := ListGDriveRemotes(cfgPath)
	if err != nil {
		t.Fatalf("ListGDriveRemotes missing: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 remotes, got %v", got)
	}

	// Arrange: write two valid drive remotes and one without token
	if err := WriteGDriveRemote(cfgPath, "kura-work", `{"access_token":"tok1"}`, "", ""); err != nil {
		t.Fatalf("WriteGDriveRemote 1: %v", err)
	}
	if err := WriteGDriveRemote(cfgPath, "kura-gdrive", `{"access_token":"tok2"}`, "", ""); err != nil {
		t.Fatalf("WriteGDriveRemote 2: %v", err)
	}
	if err := WriteGDriveRemote(cfgPath, "incomplete", "", "", ""); err != nil {
		t.Fatalf("WriteGDriveRemote 3: %v", err)
	}

	// Act
	got, err = ListGDriveRemotes(cfgPath)

	// Assert
	if err != nil {
		t.Fatalf("ListGDriveRemotes populated: %v", err)
	}
	if len(got) != 2 || got[0] != "kura-gdrive" || got[1] != "kura-work" {
		t.Fatalf("unexpected remotes: %v", got)
	}
}

func TestBuildResticEnvPreservesDBusSessionAddress(t *testing.T) {
	// Arrange
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus")

	// Act
	env := buildResticEnv(port.RepoSpec{URI: "/tmp/repo"})

	// Assert
	found := false
	for _, kv := range env {
		if kv == "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected DBUS_SESSION_BUS_ADDRESS in restic env, got %v", env)
	}
}

func TestClassifyResticError_RepoNotFound(t *testing.T) {
	// Arrange & Act
	errByCode := classifyResticError(nil, 10, "Fatal: repository does not exist", nil)
	errByMsg := classifyResticError(nil, 1, "Fatal: unable to open config file: Is there a repository at the following location?", nil)

	// Assert
	if domain.ErrorCode(errByCode) != domain.ErrCodeEngineRepoNotFound {
		t.Fatalf("expected repo_not_found for exit 10, got %v", errByCode)
	}
	if domain.ErrorCode(errByMsg) != domain.ErrCodeEngineRepoNotFound {
		t.Fatalf("expected repo_not_found for missing repo stderr, got %v", errByMsg)
	}
}

func TestCommandArgs_QuotesRcloneProgramPath(t *testing.T) {
	// Arrange
	eng := NewResticEngine("restic")
	eng.SetRclonePath(`C:\Program Files\rclone\rclone.exe`)
	spec := port.RepoSpec{URI: "rclone:kura-gdrive:KuraBackups/work"}

	// Act
	args, err := eng.commandArgs(spec, []string{"kura", "password-helper"}, "snapshots")

	// Assert
	if err != nil {
		t.Fatalf("commandArgs: %v", err)
	}
	wantOpt := "rclone.program='C:/Program Files/rclone/rclone.exe'"
	found := false
	for _, a := range args {
		if a == wantOpt {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected POSIX-quoted slash rclone.program option %q in %v", wantOpt, args)
	}
}

func TestHeadTailBuffer_PreservesHeadAndTailWithUTF8Safety(t *testing.T) {
	// Arrange
	buf := newHeadTailBuffer(16, 24)
	headPart := strings.Repeat("あ", 6)
	midPart := strings.Repeat("M", 100)
	tailPart := "FATAL: " + strings.Repeat("漢", 7)

	// Act
	_, _ = buf.Write([]byte(headPart))
	_, _ = buf.Write([]byte(midPart))
	_, _ = buf.Write([]byte(tailPart))
	out := buf.String()

	// Assert
	if !utf8.ValidString(out) {
		t.Fatalf("expected valid UTF-8 output, got invalid bytes")
	}
	if !strings.Contains(out, "truncated") {
		t.Fatalf("expected truncation marker, got %q", out)
	}
	if !strings.HasPrefix(out, strings.Repeat("あ", 5)) {
		t.Fatalf("expected valid UTF-8 head prefix, got %q", out[:min(len(out), 24)])
	}
	if !strings.HasSuffix(out, strings.Repeat("漢", 7)) {
		t.Fatalf("expected tail fatal message preserved, got %q", out)
	}
}

func TestClassifyResticError_DeadlineExceededAndTransientKeywordsAndRedaction(t *testing.T) {
	// Arrange & Act
	deadlineErr := classifyResticError(context.DeadlineExceeded, -1, "upload stalled token=ya29.secretToken123", context.DeadlineExceeded)
	rateErr := classifyResticError(nil, 1, "googleapi: Error 403: rateLimitExceeded", errors.New("exit 1"))
	pipeErr := classifyResticError(nil, 1, "write tcp: broken pipe", errors.New("exit 1"))
	streamErr := classifyResticError(nil, 1, "http2: stream error: INTERNAL_ERROR", errors.New("exit 1"))
	backendErr := classifyResticError(nil, 1, "googleapi: Error 500: Backend Error", errors.New("exit 1"))
	canceledErr := classifyResticError(context.Canceled, -1, "", context.Canceled)

	// Assert
	if domain.ErrorCode(deadlineErr) != domain.ErrCodeEngineTransient {
		t.Fatalf("expected DeadlineExceeded to classify as transient, got %v", deadlineErr)
	}
	if !errors.Is(deadlineErr, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded cause preserved")
	}
	if detail := domain.ErrorDetail(deadlineErr); strings.Contains(detail, "ya29.secretToken123") || !strings.Contains(detail, "[REDACTED]") {
		t.Fatalf("expected redacted stderr in deadline detail, got %q", detail)
	}
	if domain.ErrorCode(rateErr) != domain.ErrCodeRateLimited {
		t.Fatalf("expected rate limited classification for rateLimitExceeded, got %v (%s)", rateErr, domain.ErrorDetail(rateErr))
	}
	for _, err := range []error{pipeErr, streamErr, backendErr} {
		if domain.ErrorCode(err) != domain.ErrCodeEngineTransient {
			t.Fatalf("expected transient classification, got %v (%s)", err, domain.ErrorDetail(err))
		}
	}
	if domain.ErrorCode(canceledErr) != domain.ErrCodeCanceled {
		t.Fatalf("expected context.Canceled to classify as canceled, got %v", canceledErr)
	}
}

func TestCommandArgs_RcloneTimeoutAndProxyEnvAndCancelConfig(t *testing.T) {
	// Arrange
	t.Setenv("HTTP_PROXY", "http://proxy.local:8080")
	t.Setenv("https_proxy", "http://secure-proxy.local:8443")
	t.Setenv("NO_PROXY", "localhost,127.0.0.1")
	eng := NewResticEngine("restic")
	spec := port.RepoSpec{URI: "rclone:kura-gdrive:Kura"}

	// Act
	args, err := eng.commandArgs(spec, []string{"echo", "pw"}, "backup")
	env := buildResticEnv(spec)
	cmd := exec.CommandContext(context.Background(), "restic")
	configureResticCancel(cmd)

	// Assert
	if err != nil {
		t.Fatalf("commandArgs: %v", err)
	}
	if !slices.Contains(args, "rclone.timeout=5m") {
		t.Fatalf("expected -o rclone.timeout=5m in rclone args, got %v", args)
	}
	for _, want := range []string{
		"HTTP_PROXY=http://proxy.local:8080",
		"https_proxy=http://secure-proxy.local:8443",
		"NO_PROXY=localhost,127.0.0.1",
	} {
		if !slices.Contains(env, want) {
			t.Fatalf("expected proxy env %q in restic env", want)
		}
	}
	if cmd.Cancel == nil || cmd.WaitDelay != 10*time.Second {
		t.Fatalf("expected graceful cancel and 10s WaitDelay, got cancel=%v waitDelay=%v", cmd.Cancel != nil, cmd.WaitDelay)
	}
}

func TestParseSnapshotsAndForgetJSON_FallbacksAndDiagnostics(t *testing.T) {
	// Arrange
	snapWithNoise := []byte("warning: cache refreshed\n" + `[{"id":"11111111","short_id":"11111111"}]` + "\n")
	forgetNDJSON := []byte(`{"keep":[{"id":"22222222","short_id":"22222222"}],"remove":[]}` + "\n")
	badJSON := []byte(`{"broken":"token=ya29.secretPreviewLeak"`)

	// Act
	snaps, errSnap := parseSnapshotsJSON(snapWithNoise)
	forgetRes, errForget := parseForgetJSON(forgetNDJSON)
	_, errBad := parseForgetJSON(badJSON)

	// Assert
	if errSnap != nil || len(snaps) != 1 || snaps[0].ID != "11111111" {
		t.Fatalf("expected snapshot JSON extraction fallback to succeed, got len=%d err=%v", len(snaps), errSnap)
	}
	if errForget != nil || len(forgetRes.KeptSnapshots) != 1 || forgetRes.KeptSnapshots[0].ID != "22222222" {
		t.Fatalf("expected forget NDJSON fallback to succeed, got %+v err=%v", forgetRes, errForget)
	}
	if domain.ErrorCode(errBad) != domain.ErrCodeEngineFailed {
		t.Fatalf("expected ErrCodeEngineFailed for bad JSON, got %v", errBad)
	}
	detail := domain.ErrorDetail(errBad)
	if !strings.Contains(detail, "parse restic forget JSON") || !strings.Contains(detail, "bytes=") || strings.Contains(detail, "ya29.secretPreviewLeak") {
		t.Fatalf("expected subcmd, truncated flag, and redacted preview in detail, got %q", detail)
	}
}

func TestLimitedBufferTruncatedAndClassifyContext(t *testing.T) {
	// Arrange
	buf := newLimitedBuffer(4)
	_, _ = buf.Write([]byte("abcdef"))

	// Act
	err := classifyResticErrorWithContext("backup", nil, 1, "unexpected end of JSON input", errors.New("exit status 1"))
	lockMissingErr := classifyResticErrorWithContext("cat", nil, 1, "lock file does not exist", errors.New("exit status 1"))

	// Assert
	if !buf.Truncated() || buf.String() != "abcd" {
		t.Fatalf("expected limitedBuffer truncated=true and content abcd, got truncated=%v content=%q", buf.Truncated(), buf.String())
	}
	if detail := domain.ErrorDetail(err); !strings.Contains(detail, "restic backup (exit 1)") || !strings.Contains(detail, "unexpected end of JSON input") {
		t.Fatalf("expected subcommand and exit code context in detail, got %q", detail)
	}
	corruptLockErr := classifyResticErrorWithContext("cat", nil, 1, "ciphertext verification failed", errors.New("exit status 1"))
	truncatedUTF8 := wrapStreamJSONParseError("snapshots", 512, []byte(strings.Repeat("あ", 120)+" token="+"ya29."+"tailSecret"), errors.New("unexpected end of JSON input"))
	snapArrayLine, snapArrayErr := parseSnapshotsJSON([]byte("notice: ok\n" + `[{"id":"33333333","short_id":"33333333"}]` + "\n"))
	if !isDisappearedLockError(lockMissingErr) {
		t.Fatalf("expected disappeared lock error to be recognized")
	}
	if isDisappearedLockError(corruptLockErr) {
		t.Fatalf("expected corrupt lock error to fail closed")
	}
	if detail := domain.ErrorDetail(truncatedUTF8); !utf8.ValidString(detail) || strings.Contains(detail, "ya29.tailSecret") {
		t.Fatalf("expected valid UTF-8 redacted preview, got %q", detail)
	}
	if snapArrayErr != nil || len(snapArrayLine) != 1 || snapArrayLine[0].ID != "33333333" {
		t.Fatalf("expected snapshots array-line fallback to succeed, got len=%d err=%v", len(snapArrayLine), snapArrayErr)
	}
}

type chunkedStreamReader struct {
	chunks [][]byte
	idx    int
	off    int
}

func (c *chunkedStreamReader) Read(p []byte) (int, error) {
	for c.idx < len(c.chunks) {
		cur := c.chunks[c.idx]
		if c.off >= len(cur) {
			c.idx++
			c.off = 0
			continue
		}
		n := copy(p, cur[c.off:])
		c.off += n
		return n, nil
	}
	return 0, io.EOF
}

type repeatedPathJSONReader struct {
	prefix    []byte
	item      []byte
	suffix    []byte
	remaining int
	stage     int
	off       int
}

func newLargePathsStream(prefix, item, suffix string, count int) *repeatedPathJSONReader {
	return &repeatedPathJSONReader{
		prefix:    []byte(prefix),
		item:      []byte(item),
		suffix:    []byte(suffix),
		remaining: count,
	}
}

func (r *repeatedPathJSONReader) Read(p []byte) (int, error) {
	total := 0
	for total < len(p) {
		switch r.stage {
		case 0:
			n := copy(p[total:], r.prefix[r.off:])
			total += n
			r.off += n
			if r.off >= len(r.prefix) {
				r.stage = 1
				r.off = 0
			}
		case 1:
			if r.remaining <= 0 {
				r.stage = 2
				r.off = 0
				continue
			}
			n := copy(p[total:], r.item[r.off:])
			total += n
			r.off += n
			if r.off >= len(r.item) {
				r.remaining--
				r.off = 0
			}
		case 2:
			if r.off >= len(r.suffix) {
				if total == 0 {
					return 0, io.EOF
				}
				return total, nil
			}
			n := copy(p[total:], r.suffix[r.off:])
			total += n
			r.off += n
		}
	}
	return total, nil
}

func TestParseForgetAndSnapshotsStream_HandlesOver64MiBAndCapsPaths(t *testing.T) {
	// Arrange: generate >70 MiB JSON streams with huge paths arrays
	const pathItem = `"/home/user/projects/deep/nested/directory/structure/file_0123456789abcdef.txt",`
	const repeatCount = 920_000

	forgetStream := newLargePathsStream(
		`[{"tags":["profile:work"],"host":"desk","paths":null,"keep":[{"id":"aaaa1111bbbb2222","short_id":"aaaa1111","time":"2026-12-07T08:00:00Z","paths":[`,
		pathItem,
		`"/home/user/last.txt"],"tags":["profile:work"]}],"remove":[{"id":"cccc3333dddd4444","short_id":"cccc3333","time":"2026-12-06T08:00:00Z","paths":["/only/one.txt"]}]}]`,
		repeatCount,
	)
	snapStream := newLargePathsStream(
		`[{"id":"eeee5555ffff6666","short_id":"eeee5555","time":"2026-12-07T09:00:00Z","paths":[`,
		pathItem,
		`"/home/user/final.txt"],"summary":{"total_bytes_processed":4096}}]`,
		repeatCount,
	)

	// Act
	forgetRes, forgetErr := parseForgetJSONStream(forgetStream)
	snaps, snapErr := parseSnapshotsJSONStream(snapStream)

	// Assert
	if forgetErr != nil {
		t.Fatalf("parseForgetJSONStream(>70MiB) failed: %v", forgetErr)
	}
	if len(forgetRes.KeptSnapshots) != 1 || len(forgetRes.RemovedSnapshots) != 1 {
		t.Fatalf("unexpected forget counts: kept=%d removed=%d", len(forgetRes.KeptSnapshots), len(forgetRes.RemovedSnapshots))
	}
	if len(forgetRes.KeptSnapshots[0].Paths) != maxSnapshotPaths {
		t.Fatalf("expected kept snapshot paths capped at %d, got %d", maxSnapshotPaths, len(forgetRes.KeptSnapshots[0].Paths))
	}
	if snapErr != nil {
		t.Fatalf("parseSnapshotsJSONStream(>70MiB) failed: %v", snapErr)
	}
	if len(snaps) != 1 || snaps[0].ID != "eeee5555ffff6666" || snaps[0].Size != 4096 {
		t.Fatalf("unexpected snapshot decoded: %+v", snaps)
	}
	if len(snaps[0].Paths) != maxSnapshotPaths {
		t.Fatalf("expected snapshot paths capped at %d, got %d", maxSnapshotPaths, len(snaps[0].Paths))
	}
}

func TestParseStreamEdgeCases_EmptyNullNoiseAndListFiles(t *testing.T) {
	// Arrange & Act
	emptySnaps, errEmptySnaps := parseSnapshotsJSONStream(strings.NewReader("   \n"))
	nullSnaps, errNullSnaps := parseSnapshotsJSONStream(strings.NewReader("null\n"))
	emptyForget, errEmptyForget := parseForgetJSONStream(strings.NewReader(""))
	nullForget, errNullForget := parseForgetJSONStream(strings.NewReader("null"))
	_, errNoiseOnly := parseForgetJSONStream(strings.NewReader("not json at all\n"))
	lsEntries, errLS := parseListFilesNDJSONStream(&chunkedStreamReader{
		chunks: [][]byte{
			[]byte(`{"struct_type":"node","name":"a.txt","type":"file","path":"/a.txt","size":12}` + "\n"),
			[]byte(`{"message_type":"summary"}` + "\n"),
		},
	})

	// Assert
	if errEmptySnaps != nil || len(emptySnaps) != 0 || errNullSnaps != nil || len(nullSnaps) != 0 {
		t.Fatalf("expected empty/null snapshots to succeed cleanly: err=%v/%v", errEmptySnaps, errNullSnaps)
	}
	if errEmptyForget != nil || len(emptyForget.KeptSnapshots) != 0 || errNullForget != nil || len(nullForget.KeptSnapshots) != 0 {
		t.Fatalf("expected empty/null forget to succeed cleanly: err=%v/%v", errEmptyForget, errNullForget)
	}
	if domain.ErrorCode(errNoiseOnly) != domain.ErrCodeEngineFailed {
		t.Fatalf("expected non-JSON noise-only stream to fail, got %v", errNoiseOnly)
	}
	if errLS != nil || len(lsEntries) != 1 || lsEntries[0].Path != "/a.txt" {
		t.Fatalf("unexpected ListFiles stream result: %+v err=%v", lsEntries, errLS)
	}
}

func TestParseStream_BracketAndNullWarningsTrailingLogsNullElementsAndTruncatedPEM(t *testing.T) {
	// Arrange
	snapsWithLogs := "[WARN] cache lock busy\nnull pointer warning\n" +
		`[null,{"id":"12345678","short_id":"12345678"}]` +
		"\n[INFO] finished cleanly\n"
	forgetWithLogs := "[INFO] applying policy\n" +
		`[{"keep":[null,{"id":"87654321","short_id":"87654321"}],"remove":[null]}]` +
		"\nwarning: trailing summary line\n"
	truncPEM := "-----BEGIN " + "PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcw_TRUNCATED"

	// Act
	snaps, errSnaps := parseSnapshotsJSONStream(strings.NewReader(snapsWithLogs))
	forgetRes, errForget := parseForgetJSONStream(strings.NewReader(forgetWithLogs))
	pemErr := wrapStreamJSONParseError("forget", 1024, []byte(truncPEM), io.ErrUnexpectedEOF)

	// Assert
	if errSnaps != nil || len(snaps) != 1 || snaps[0].ID != "12345678" {
		t.Fatalf("expected [WARN]/null-line skipped, null element dropped, and trailing log tolerated; got snaps=%+v err=%v", snaps, errSnaps)
	}
	if errForget != nil || len(forgetRes.KeptSnapshots) != 1 || forgetRes.KeptSnapshots[0].ID != "87654321" || len(forgetRes.RemovedSnapshots) != 0 {
		t.Fatalf("expected forget stream to skip [INFO], drop null entries, and tolerate trailing log; got res=%+v err=%v", forgetRes, errForget)
	}
	if detail := domain.ErrorDetail(pemErr); strings.Contains(detail, "MIIEvQIBADAN") || !strings.Contains(detail, "[REDACTED]") {
		t.Fatalf("expected truncated PEM private key masked in preview, got %q", detail)
	}
}

func TestGDriveRateLimitClassificationConnectionsAndCustomClientID(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "rclone.conf")
	if err := WriteGDriveRemote(cfgPath, "shared", `{"access_token":"tok"}`, "", ""); err != nil {
		t.Fatalf("WriteGDriveRemote shared: %v", err)
	}
	if err := WriteGDriveRemote(cfgPath, "custom", `{"access_token":"tok"}`, "12345.apps.googleusercontent.com", "sec"); err != nil {
		t.Fatalf("WriteGDriveRemote custom: %v", err)
	}
	eng := NewResticEngine("restic")
	spec := port.RepoSpec{URI: "rclone:shared:Kura", RcloneConnections: 2}
	realGDriveErr := `rclone: ERROR : data/b2/abc: Post request rcat error: googleapi: Error 403: Quota exceeded for quota metric 'Queries' and limit 'Previous quota: Requests per minute' of service 'drive.googleapis.com' for consumer 'project_number:202264815644'. "quota_limit": "defaultPerMinutePerProject", "reason": "RATE_LIMIT_EXCEEDED", rateLimitExceeded`
	quotedEmptyPath := filepath.Join(tmp, "quoted.conf")
	if err := os.WriteFile(quotedEmptyPath, []byte("[quoted-empty]\ntype = drive\nclient_id = \"\"\n[single-empty]\ntype = drive\nclient_id = ''\n"), 0o600); err != nil {
		t.Fatalf("write quoted.conf: %v", err)
	}
	nonRateErr := `Fatal: unable to allocate 4294967296 bytes on disk`
	diskQuotaErr := `write /mnt/backup/data/ab/cd: disk quota exceeded`
	storageQuotaErr := `googleapi: Error 403: The user's Drive storage quota has been exceeded., storageQuotaExceeded`

	// Act
	args, argsErr := eng.commandArgs(spec, []string{"echo", "pw"}, "backup")
	rateClassified := classifyResticErrorWithContext("backup", nil, 1, realGDriveErr, errors.New("exit 1"))
	nonRateClassified := classifyResticErrorWithContext("backup", nil, 1, nonRateErr, errors.New("exit 1"))
	diskQuotaClassified := classifyResticErrorWithContext("backup", nil, 1, diskQuotaErr, errors.New("exit 1"))
	storageQuotaClassified := classifyResticErrorWithContext("backup", nil, 1, storageQuotaErr, errors.New("exit 1"))
	hasShared := HasGDriveCustomClientID(cfgPath, "shared")
	hasCustom := HasGDriveCustomClientID(cfgPath, "custom")
	hasMissing := HasGDriveCustomClientID(filepath.Join(tmp, "missing.conf"), "custom")
	hasDoubleQuotedEmpty := HasGDriveCustomClientID(quotedEmptyPath, "quoted-empty")
	hasSingleQuotedEmpty := HasGDriveCustomClientID(quotedEmptyPath, "single-empty")

	// Assert
	if argsErr != nil || !slices.Contains(args, "rclone.connections=2") {
		t.Fatalf("expected -o rclone.connections=2 in args, got %v err=%v", args, argsErr)
	}
	if domain.ErrorCode(rateClassified) != domain.ErrCodeRateLimited {
		t.Fatalf("expected ErrCodeRateLimited for real GDrive quota error, got %v", rateClassified)
	}
	if domain.ErrorCode(nonRateClassified) != domain.ErrCodeEngineFailed {
		t.Fatalf("expected 4294967296 bytes not to trigger rate limit classification, got %v", nonRateClassified)
	}
	if domain.ErrorCode(diskQuotaClassified) != domain.ErrCodeEngineFailed {
		t.Fatalf("expected disk quota exceeded not to classify as rate limited, got %v", diskQuotaClassified)
	}
	if domain.ErrorCode(storageQuotaClassified) != domain.ErrCodeGDriveStorageFull {
		t.Fatalf("expected storageQuotaExceeded to classify as ErrCodeGDriveStorageFull, got %v", storageQuotaClassified)
	}
	if hasShared || !hasCustom || hasMissing || hasDoubleQuotedEmpty || hasSingleQuotedEmpty {
		t.Fatalf("unexpected HasGDriveCustomClientID results: shared=%v custom=%v missing=%v dq=%v sq=%v", hasShared, hasCustom, hasMissing, hasDoubleQuotedEmpty, hasSingleQuotedEmpty)
	}
}

func TestClassifyGDriveErrors_Comprehensive(t *testing.T) {
	// Arrange
	cases := []struct {
		name     string
		exitCode int
		stderr   string
		wantCode string
	}{
		{name: "401 authError", exitCode: 1, stderr: "googleapi: Error 401: Invalid Credentials, authError", wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "401 Invalid Credentials", exitCode: 1, stderr: "rclone: ERROR : Invalid Credentials", wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "OAuth access_denied", exitCode: 1, stderr: `oauth2: "access_denied" "User denied access"`, wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "401 generic googleapi", exitCode: 1, stderr: "rclone: googleapi: Error 401: Unauthorized", wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "OAuth invalid_grant", exitCode: 1, stderr: `oauth2: "invalid_grant" "Token has been expired or revoked."`, wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "OAuth token expired or revoked", exitCode: 1, stderr: "Token has been expired or revoked", wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "OAuth invalid_client", exitCode: 1, stderr: `oauth2: "invalid_client" "The OAuth client was not found."`, wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "OAuth unauthorized_client", exitCode: 1, stderr: `oauth2: "unauthorized_client"`, wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "OAuth deleted_client", exitCode: 1, stderr: `oauth2: "deleted_client"`, wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "rclone couldn't fetch token", exitCode: 1, stderr: "couldn't fetch token - maybe it has expired? - refresh with rclone config reconnect", wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "oauth2 cannot fetch token 400", exitCode: 1, stderr: "oauth2: cannot fetch token: 400 Bad Request", wantCode: domain.ErrCodeGDriveAuthFailed},
		{name: "token fetch transient i/o timeout", exitCode: 1, stderr: `rclone: ERROR : couldn't fetch token: Post "https://oauth2.googleapis.com/token": dial tcp: i/o timeout`, wantCode: domain.ErrCodeEngineTransient},
		{name: "token fetch transient 503", exitCode: 1, stderr: "rclone: ERROR : oauth2: cannot fetch token: 503 Service Unavailable", wantCode: domain.ErrCodeEngineTransient},
		{name: "token fetch rate limited 429", exitCode: 1, stderr: "rclone: ERROR : oauth2: cannot fetch token: 429 Too Many Requests", wantCode: domain.ErrCodeRateLimited},
		{name: "token fetch invalid_grant", exitCode: 1, stderr: `rclone: ERROR : oauth2: cannot fetch token: 400 Bad Request\nResponse: {"error":"invalid_grant"}`, wantCode: domain.ErrCodeGDriveAuthFailed},

		{name: "403 dailyLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: Daily Limit Exceeded., dailyLimitExceeded", wantCode: domain.ErrCodeGDriveDailyLimit},
		{name: "403 dailyLimitExceededUnreg", exitCode: 1, stderr: "googleapi: Error 403: Daily Limit for Unauthenticated Use Exceeded., dailyLimitExceededUnreg", wantCode: domain.ErrCodeGDriveDailyLimit},
		{name: "403 Daily Limit Exceeded phrase", exitCode: 1, stderr: "googleapi: Error 403: Daily Limit Exceeded", wantCode: domain.ErrCodeGDriveDailyLimit},

		{name: "403 rateLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: Rate limit exceeded., rateLimitExceeded", wantCode: domain.ErrCodeRateLimited},
		{name: "403 userRateLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: User rate limit exceeded., userRateLimitExceeded", wantCode: domain.ErrCodeRateLimited},
		{name: "403 sharingRateLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: Sharing rate limit exceeded., sharingRateLimitExceeded", wantCode: domain.ErrCodeRateLimited},
		{name: "403 UrlLeaseLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: URL lease limit exceeded., UrlLeaseLimitExceeded", wantCode: domain.ErrCodeRateLimited},
		{name: "429 Too Many Requests", exitCode: 1, stderr: "googleapi: Error 429: Too Many Requests", wantCode: domain.ErrCodeRateLimited},

		{name: "403 storageQuotaExceeded", exitCode: 1, stderr: "googleapi: Error 403: The user's Drive storage quota has been exceeded., storageQuotaExceeded", wantCode: domain.ErrCodeGDriveStorageFull},
		{name: "403 Drive storage quota phrase", exitCode: 1, stderr: "The user's Drive storage quota has been exceeded", wantCode: domain.ErrCodeGDriveStorageFull},

		{name: "403 activeItemCreationLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: Active item creation limit exceeded., activeItemCreationLimitExceeded", wantCode: domain.ErrCodeGDriveItemLimit},
		{name: "403 numChildrenInNonRootLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: Folder child limit exceeded., numChildrenInNonRootLimitExceeded", wantCode: domain.ErrCodeGDriveItemLimit},
		{name: "403 teamDriveFileLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: Shared drive file limit exceeded., teamDriveFileLimitExceeded", wantCode: domain.ErrCodeGDriveItemLimit},
		{name: "403 myDriveHierarchyDepthLimitExceeded", exitCode: 1, stderr: "googleapi: Error 403: Hierarchy too deep., myDriveHierarchyDepthLimitExceeded", wantCode: domain.ErrCodeGDriveItemLimit},
		{name: "403 teamDriveHierarchyTooDeep", exitCode: 1, stderr: "googleapi: Error 403: Shared drive hierarchy too deep., teamDriveHierarchyTooDeep", wantCode: domain.ErrCodeGDriveItemLimit},

		{name: "403 domainPolicy", exitCode: 1, stderr: "googleapi: Error 403: The domain administrators have disabled Drive apps., domainPolicy", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 accessNotConfigured", exitCode: 1, stderr: "googleapi: Error 403: Google Drive API has not been used in project., accessNotConfigured", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 insufficientFilePermissions", exitCode: 1, stderr: "googleapi: Error 403: Insufficient permissions for this file., insufficientFilePermissions", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 insufficientPermissions", exitCode: 1, stderr: "googleapi: Error 403: Request had insufficient authentication scopes., insufficientPermissions", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 appNotAuthorizedToFile", exitCode: 1, stderr: "googleapi: Error 403: App not authorized to file., appNotAuthorizedToFile", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 teamDriveMembershipRequired", exitCode: 1, stderr: "googleapi: Error 403: Shared drive membership required., teamDriveMembershipRequired", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 cannotModifyInheritedTeamDrivePermission", exitCode: 1, stderr: "googleapi: Error 403: Cannot modify inherited permission., cannotModifyInheritedTeamDrivePermission", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 fileOwnerNotMemberOfTeamDrive", exitCode: 1, stderr: "googleapi: Error 403: File owner is not a member of shared drive., fileOwnerNotMemberOfTeamDrive", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 fileWriterTeamDriveMoveInDisabled", exitCode: 1, stderr: "googleapi: Error 403: Move into shared drive disabled., fileWriterTeamDriveMoveInDisabled", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 teamDrivesFolderMoveInNotSupported", exitCode: 1, stderr: "googleapi: Error 403: Moving folders into shared drives is not supported., teamDrivesFolderMoveInNotSupported", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 teamDrivesParentLimit", exitCode: 1, stderr: "googleapi: Error 403: Shared drive parent limit., teamDrivesParentLimit", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 downloadRestrictedForRevision", exitCode: 1, stderr: "googleapi: Error 403: Download restricted for revision., downloadRestrictedForRevision", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 download_restricted_for_revision", exitCode: 1, stderr: "googleapi: Error 403: Download restricted for revision., download_restricted_for_revision", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 fileNotDownloadable", exitCode: 1, stderr: "googleapi: Error 403: Only files with binary content can be downloaded., fileNotDownloadable", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 fileNotExportable", exitCode: 1, stderr: "googleapi: Error 403: Export only supports Docs Editors files., fileNotExportable", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 emailMessage", exitCode: 1, stderr: "googleapi: Error 403: Email message not allowed., emailMessage", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 sendNotificationEmails", exitCode: 1, stderr: "googleapi: Error 403: Notification emails required., sendNotificationEmails", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 sendNotificationEmail singular", exitCode: 1, stderr: "googleapi: Error 403: Notification email required., sendNotificationEmail", wantCode: domain.ErrCodeGDrivePermission},
		{name: "403 generic fallback", exitCode: 1, stderr: "googleapi: Error 403: Forbidden", wantCode: domain.ErrCodeGDrivePermission},

		{name: "404 googleapi", exitCode: 1, stderr: "googleapi: Error 404: File not found: 1AbCdEf., notFound", wantCode: domain.ErrCodeGDriveNotFound},
		{name: "404 notFound reason", exitCode: 1, stderr: `rclone: {"reason":"notFound"}`, wantCode: domain.ErrCodeGDriveNotFound},
		{name: "404 File not found", exitCode: 1, stderr: "rclone: File not found: folder123", wantCode: domain.ErrCodeGDriveNotFound},
		{name: "restic exit 10 repo not found takes precedence over 404", exitCode: 10, stderr: "rclone: googleapi: Error 404: File not found: config, notFound\nFatal: repository does not exist", wantCode: domain.ErrCodeEngineRepoNotFound},

		{name: "400 badRequest", exitCode: 1, stderr: "googleapi: Error 400: Invalid Value, badRequest", wantCode: domain.ErrCodeGDriveBadRequest},
		{name: "400 illegalKeepForeverModification", exitCode: 1, stderr: "googleapi: Error 400: Cannot modify keepForever., illegalKeepForeverModification", wantCode: domain.ErrCodeGDriveBadRequest},
		{name: "400 invalidSharingRequest", exitCode: 1, stderr: "googleapi: Error 400: Invalid sharing request., invalidSharingRequest", wantCode: domain.ErrCodeGDriveBadRequest},
		{name: "400 generic googleapi", exitCode: 1, stderr: "googleapi: Error 400: Bad Request", wantCode: domain.ErrCodeGDriveBadRequest},

		{name: "500 backendError", exitCode: 1, stderr: "googleapi: Error 500: Backend Error, backendError", wantCode: domain.ErrCodeEngineTransient},
		{name: "500 internalError", exitCode: 1, stderr: "googleapi: Error 500: Internal Error, internalError", wantCode: domain.ErrCodeEngineTransient},
		{name: "500 Internal Server Error", exitCode: 1, stderr: "500 Internal Server Error", wantCode: domain.ErrCodeEngineTransient},
		{name: "502 Bad Gateway", exitCode: 1, stderr: "googleapi: Error 502: Bad Gateway", wantCode: domain.ErrCodeEngineTransient},
		{name: "503 Service Unavailable", exitCode: 1, stderr: "googleapi: Error 503: Service Unavailable", wantCode: domain.ErrCodeEngineTransient},
		{name: "504 Gateway Timeout", exitCode: 1, stderr: "googleapi: Error 504: Gateway Timeout", wantCode: domain.ErrCodeEngineTransient},

		{name: "false-positive guard local disk quota exceeded", exitCode: 1, stderr: "write /mnt/backup/data/ab/cd: disk quota exceeded", wantCode: domain.ErrCodeEngineFailed},
		{name: "false-positive guard local no space left on device", exitCode: 1, stderr: "write /mnt/backup/data/ab/cd: no space left on device", wantCode: domain.ErrCodeEngineFailed},
		{name: "false-positive guard 4294967296 bytes", exitCode: 1, stderr: "Fatal: unable to allocate 4294967296 bytes on disk", wantCode: domain.ErrCodeEngineFailed},
	}

	// Act & Assert
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyResticErrorWithContext("backup", nil, tc.exitCode, tc.stderr, errors.New("exit"))
			if got := domain.ErrorCode(err); got != tc.wantCode {
				t.Fatalf("classifyResticErrorWithContext(%q) = %q, want %q", tc.stderr, got, tc.wantCode)
			}
		})
	}

	// Assert: disappeared lock detection remains intact for Google Drive 404 lock errors
	lockNotFoundErr := classifyResticErrorWithContext("cat", nil, 1, "googleapi: Error 404: File not found: lock123., notFound", errors.New("exit 1"))
	if !isDisappearedLockError(lockNotFoundErr) {
		t.Fatalf("expected Google Drive 404 lock error to still satisfy isDisappearedLockError, got %v", lockNotFoundErr)
	}
}

func TestClassifyRcloneError_AllCategoriesAndRedaction(t *testing.T) {
	// Arrange
	secretToken := "ya29." + "oauthSecretLeak12345"
	cause := errors.New("exit status 1")

	// Act
	authErr := classifyRcloneError(nil, cause, `Failed to authorize: oauth2: "invalid_client" token=`+secretToken)
	permErr := classifyRcloneError(nil, cause, "googleapi: Error 403: Drive API not enabled, accessNotConfigured")
	rateErr := classifyRcloneError(nil, cause, "googleapi: Error 429: Too Many Requests")
	srvErr := classifyRcloneError(nil, cause, "googleapi: Error 503: Service Unavailable")
	cancelErr := classifyRcloneError(context.Canceled, cause, "signal: killed")
	deadlineErr := classifyRcloneError(context.DeadlineExceeded, cause, "")
	genericErr := classifyRcloneError(nil, cause, "unexpected rclone failure")

	// Assert
	if domain.ErrorCode(authErr) != domain.ErrCodeGDriveAuthFailed {
		t.Fatalf("expected ErrCodeGDriveAuthFailed, got %v", authErr)
	}
	if strings.Contains(domain.ErrorDetail(authErr), secretToken) {
		t.Fatalf("expected OAuth token redacted in classifyRcloneError detail, got %q", domain.ErrorDetail(authErr))
	}
	if domain.ErrorCode(permErr) != domain.ErrCodeGDrivePermission {
		t.Fatalf("expected ErrCodeGDrivePermission, got %v", permErr)
	}
	if domain.ErrorCode(rateErr) != domain.ErrCodeRateLimited {
		t.Fatalf("expected ErrCodeRateLimited, got %v", rateErr)
	}
	if domain.ErrorCode(srvErr) != domain.ErrCodeEngineTransient {
		t.Fatalf("expected ErrCodeEngineTransient, got %v", srvErr)
	}
	if domain.ErrorCode(cancelErr) != domain.ErrCodeCanceled {
		t.Fatalf("expected ErrCodeCanceled, got %v", cancelErr)
	}
	if domain.ErrorCode(deadlineErr) != domain.ErrCodeEngineTransient {
		t.Fatalf("expected ErrCodeEngineTransient for deadline, got %v", deadlineErr)
	}
	if domain.ErrorCode(genericErr) != domain.ErrCodeEngineFailed {
		t.Fatalf("expected ErrCodeEngineFailed, got %v", genericErr)
	}
	accessDeniedErr := classifyRcloneError(nil, cause, "error=access_denied")
	if domain.ErrorCode(accessDeniedErr) != domain.ErrCodeGDriveAuthFailed {
		t.Fatalf("expected ErrCodeGDriveAuthFailed for access_denied, got %v", accessDeniedErr)
	}
	tokenTimeoutErr := classifyRcloneError(nil, cause, `couldn't fetch token: Post "https://oauth2.googleapis.com/token": dial tcp: i/o timeout`)
	if domain.ErrorCode(tokenTimeoutErr) != domain.ErrCodeEngineTransient {
		t.Fatalf("expected ErrCodeEngineTransient for token fetch timeout, got %v", tokenTimeoutErr)
	}
}

func TestClassifyResticErrorForRepo_LocalPathsAndLocalRepoNeverMisclassifyAsGDrive(t *testing.T) {
	// Arrange
	cases := []struct {
		name    string
		repoURI string
		stderr  string
	}{
		{name: "local repo NotFoundError.ts", repoURI: "/mnt/backup/repo", stderr: "open /home/user/src/NotFoundError.ts: permission denied"},
		{name: "local repo EmailMessage.msg", repoURI: "/mnt/backup/repo", stderr: "stat /home/user/docs/EmailMessage.msg: input/output error"},
		{name: "local repo BadRequest.go", repoURI: "/mnt/backup/repo", stderr: "open /home/user/app/BadRequest.go: permission denied"},
		{name: "local repo AuthError.go", repoURI: "/mnt/backup/repo", stderr: "open /home/user/app/AuthError.go: permission denied"},
		{name: "local repo DomainPolicy.yaml", repoURI: "/mnt/backup/repo", stderr: "open /home/user/config/DomainPolicy.yaml: permission denied"},
		{name: "local repo InternalError.ts", repoURI: "/mnt/backup/repo", stderr: "open /home/user/src/InternalError.ts: permission denied"},
		{name: "local repo storageQuotaExceeded filename", repoURI: "/mnt/backup/repo", stderr: "open /home/user/storageQuotaExceeded.log: permission denied"},
		{name: "rclone repo local NotFoundError.ts", repoURI: "rclone:kura-gdrive:Kura", stderr: "open /home/user/src/NotFoundError.ts: permission denied"},
		{name: "rclone repo local EmailMessage.msg", repoURI: "rclone:kura-gdrive:Kura", stderr: "stat /home/user/docs/EmailMessage.msg: input/output error"},
		{name: "rclone repo local BadRequest.go", repoURI: "rclone:kura-gdrive:Kura", stderr: "open /home/user/app/BadRequest.go: permission denied"},
		{name: "rclone repo mixed log with local NotFoundError.ts", repoURI: "rclone:kura-gdrive:Kura", stderr: "rclone: INFO : upload started\nopen /home/user/src/NotFoundError.ts: permission denied"},
		{name: "rclone repo path segment /BadRequest.go on rclone line", repoURI: "rclone:kura-gdrive:Kura", stderr: "rclone: ERROR : /home/user/app/BadRequest.go: permission denied"},
	}

	// Act & Assert
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyResticErrorForRepo(tc.repoURI, "backup", nil, 1, tc.stderr, errors.New("exit 1"))
			if got := domain.ErrorCode(err); got != domain.ErrCodeEngineFailed {
				t.Fatalf("classifyResticErrorForRepo(%q, %q) = %q, want %q", tc.repoURI, tc.stderr, got, domain.ErrCodeEngineFailed)
			}
		})
	}

	// Assert: rclone repo with actual Google Drive API error still classifies properly
	gdriveErr := classifyResticErrorForRepo("rclone:kura-gdrive:Kura", "backup", nil, 1, "rclone: ERROR : googleapi: Error 404: File not found: 1AbCd., notFound", errors.New("exit 1"))
	if domain.ErrorCode(gdriveErr) != domain.ErrCodeGDriveNotFound {
		t.Fatalf("expected ErrCodeGDriveNotFound for rclone repo API 404, got %v", gdriveErr)
	}
}
