//declscope:namespace restic

package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func placeRcloneCopyOrSymlink(t *testing.T, rcloneBin, destDir string) string {
	t.Helper()
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", destDir, err)
	}
	name := "rclone"
	if runtime.GOOS == "windows" {
		name = "rclone.exe"
	}
	dst := filepath.Join(destDir, name)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(rcloneBin, dst); err == nil {
			return dst
		}
	}
	// Build a tiny forwarding wrapper instead of copying rcloneBin directly because
	// package-manager shims (e.g. Chocolatey on Windows) break when relocated.
	srcDir := t.TempDir()
	mainGo := `package main

import (
	"errors"
	"os"
	"os/exec"
)

func main() {
	cmd := exec.Command(` + strconv.Quote(rcloneBin) + `, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			os.Exit(ee.ExitCode())
		}
		os.Exit(1)
	}
}
`
	mainPath := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(mainPath, []byte(mainGo), 0o600); err != nil {
		t.Fatalf("write rclone wrapper main.go: %v", err)
	}
	cmd := exec.Command("go", "build", "-o", dst, mainPath) //nolint:gosec // compiles tiny test wrapper in temp dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build rclone wrapper: %v (%s)", err, string(out))
	}
	return dst
}

// Reproduces bug in internal/adapter/engine/restic.go (Backup, lines 98-160):
// When restic exits with code 3 because some source files could not be read,
// restic writes {"message_type":"error",...} NDJSON events to stderr, not stdout.
// ResticEngine.Backup only parses stdout for error events, so res.SkippedCount stays 0
// and BackupUseCase marks the partial backup as RunStatusSuccess instead of RunStatusWarning.
func TestBugHunt_ResticBackup_ExitCode3CountsSkippedFilesFromStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod 000 unreadable file test requires POSIX permissions")
	}
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses chmod 000 read permissions")
	}
	resticBin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic binary not found in PATH")
	}

	dir := t.TempDir()
	repoDir := filepath.Join(dir, "repo")
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	readableFile := filepath.Join(srcDir, "readable.txt")
	unreadableFile := filepath.Join(srcDir, "unreadable.txt")
	if err := os.WriteFile(readableFile, []byte("ok\n"), 0o600); err != nil {
		t.Fatalf("write readable.txt: %v", err)
	}
	if err := os.WriteFile(unreadableFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatalf("write unreadable.txt: %v", err)
	}
	if err := os.Chmod(unreadableFile, 0o000); err != nil {
		t.Fatalf("chmod unreadable.txt: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadableFile, 0o600) })

	pwHelper := buildTestPasswordHelper(t, dir, "bughunt-pass-1")
	eng := NewResticEngine(resticBin)
	eng.SetRuntimeDir(filepath.Join(dir, "runtime"))
	spec := port.RepoSpec{URI: repoDir}
	passCmd := []string{pwHelper}
	ctx := context.Background()

	if err := eng.Init(ctx, spec, passCmd); err != nil {
		t.Fatalf("Init: %v", err)
	}

	res, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{readableFile, unreadableFile},
		Tags:        []string{"profile:bughunt"},
	}, nil)
	if err != nil {
		t.Fatalf("expected partial backup (exit code 3) to succeed with skipped count, got err=%v", err)
	}
	if res.SnapshotID == "" {
		t.Fatalf("expected non-empty snapshot ID on partial backup")
	}
	if res.SkippedCount < 1 {
		t.Fatalf("expected SkippedCount >= 1 when unreadable file causes restic exit code 3, got SkippedCount=%d (DetailLog=%q)", res.SkippedCount, res.DetailLog)
	}
}

// Reproduces bug in internal/adapter/engine/restic.go (Restore, lines 415-421):
// Restore passes req.Include paths verbatim to restic --include=<path> without escaping
// glob metacharacters ('[', ']', '*', '?'). A real snapshot path returned by ListFiles
// such as "report [2026].txt" is interpreted by restic as a character class pattern,
// causing a silent 0-file restore with no error.
func TestBugHunt_ResticRestore_IncludePathWithGlobMetacharacters(t *testing.T) {
	resticBin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic binary not found in PATH")
	}

	dir := t.TempDir()
	repoDir := filepath.Join(dir, "repo")
	srcDir := filepath.Join(dir, "src")
	restoreDir := filepath.Join(dir, "restored")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.MkdirAll(restoreDir, 0o700); err != nil {
		t.Fatalf("mkdir restored: %v", err)
	}

	targetFile := filepath.Join(srcDir, "report [2026].txt")
	otherFile := filepath.Join(srcDir, "other.txt")
	const wantContent = "quarterly report 2026\n"
	if err := os.WriteFile(targetFile, []byte(wantContent), 0o600); err != nil {
		t.Fatalf("write target file: %v", err)
	}
	if err := os.WriteFile(otherFile, []byte("other\n"), 0o600); err != nil {
		t.Fatalf("write other file: %v", err)
	}

	pwHelper := buildTestPasswordHelper(t, dir, "bughunt-pass-2")
	eng := NewResticEngine(resticBin)
	eng.SetRuntimeDir(filepath.Join(dir, "runtime"))
	spec := port.RepoSpec{URI: repoDir}
	passCmd := []string{pwHelper}
	ctx := context.Background()

	if err := eng.Init(ctx, spec, passCmd); err != nil {
		t.Fatalf("Init: %v", err)
	}
	bk, err := eng.Backup(ctx, spec, domain.BackupRequest{
		PasswordCmd: passCmd,
		Files:       []string{targetFile, otherFile},
		Tags:        []string{"profile:bughunt"},
	}, nil)
	if err != nil || bk.SnapshotID == "" {
		t.Fatalf("Backup: res=%+v err=%v", bk, err)
	}

	entries, err := eng.ListFiles(ctx, spec, passCmd, bk.SnapshotID)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	var snapshotPath string
	for _, e := range entries {
		if e.Type == "file" && e.Name == "report [2026].txt" {
			snapshotPath = e.Path
			break
		}
	}
	if snapshotPath == "" {
		t.Fatalf("expected report [2026].txt in ListFiles, got %+v", entries)
	}

	if err := eng.Restore(ctx, spec, domain.RestoreRequest{
		PasswordCmd: passCmd,
		SnapshotID:  bk.SnapshotID,
		TargetDir:   restoreDir,
		Include:     []string{snapshotPath},
		Overwrite:   false,
	}, nil); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	var restoredFile string
	if err := filepath.WalkDir(restoreDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && d.Name() == "report [2026].txt" {
			restoredFile = p
		}
		return nil
	}); err != nil {
		t.Fatalf("walk restoreDir: %v", err)
	}
	if restoredFile == "" {
		t.Fatalf("expected %q to be restored via Include=[%q], but restoreDir was empty or missing target file", "report [2026].txt", snapshotPath)
	}
	got, err := os.ReadFile(restoredFile) //nolint:gosec // test temp file
	if err != nil {
		t.Fatalf("read restored file: %v", err)
	}
	if string(got) != wantContent {
		t.Fatalf("restored content = %q, want %q", string(got), wantContent)
	}
}

// Reproduces bug in internal/adapter/engine/restic.go (shellQuoteJoinForOS, line 619):
// On Linux/macOS, shellQuoteJoinForOS escapes single quotes using POSIX adjacent quoting
// ('a'\”b'). However, restic's --password-command parser does not concatenate adjacent
// quoted segments and splits the executable path at the quote boundary.
func TestBugHunt_ResticPasswordCommand_SingleQuoteInPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX single-quote escaping path applies to non-Windows password-command")
	}
	resticBin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic binary not found in PATH")
	}

	dir := t.TempDir()
	quotedDir := filepath.Join(dir, "O'Brien tools")
	if err := os.MkdirAll(quotedDir, 0o700); err != nil {
		t.Fatalf("mkdir quotedDir: %v", err)
	}
	pwHelper := buildTestPasswordHelper(t, quotedDir, "bughunt-pass-3")

	eng := NewResticEngine(resticBin)
	eng.SetRuntimeDir(filepath.Join(dir, "runtime"))
	spec := port.RepoSpec{URI: filepath.Join(dir, "repo")}

	if err := eng.Init(context.Background(), spec, []string{pwHelper}); err != nil {
		t.Fatalf("Init with single quote in password-command path %q failed: %v", pwHelper, err)
	}
}

// Reproduces bugs in internal/adapter/engine/restic.go (commandArgs, lines 512-516;
// shellQuoteJoinForOS, line 619):
//  1. rclone.program is always quoted with shellQuoteJoinForOS(..., "linux"), whose '\”
//     escaping is split into separate tokens by restic's rclone.program parser on all OSes.
//  2. restic parses -o with pflag StringSlice (CSV), so a comma in rclonePath splits the
//     option value and fails with "single-quoted string not terminated" on all OSes.
func TestBugHunt_ResticRcloneProgram_SingleQuoteAndCommaInPath(t *testing.T) {
	resticBin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic binary not found in PATH")
	}
	rcloneBin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone binary not found in PATH")
	}

	cases := []struct {
		name    string
		dirName string
	}{
		{name: "single_quote", dirName: "O'Brien rclone"},
		{name: "comma", dirName: "tools,v1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			rcloneConf := filepath.Join(dir, "rclone.conf")
			rcloneConfBody := "[kura-local-base]\ntype = local\n\n[kura-local]\ntype = alias\nremote = kura-local-base:" + filepath.Clean(dir) + "\n"
			if err := os.WriteFile(rcloneConf, []byte(rcloneConfBody), 0o600); err != nil {
				t.Fatalf("write rclone.conf: %v", err)
			}
			rcloneWrapped := placeRcloneCopyOrSymlink(t, rcloneBin, filepath.Join(dir, tc.dirName))
			pwHelper := buildTestPasswordHelper(t, dir, "bughunt-pass-4")

			eng := NewResticEngine(resticBin)
			eng.SetRclonePath(rcloneWrapped)
			eng.SetRuntimeDir(filepath.Join(dir, "runtime"))
			spec := port.RepoSpec{
				URI: "rclone:kura-local:rclone-repo",
				Env: map[string]string{"RCLONE_CONFIG": rcloneConf},
			}

			if err := eng.Init(context.Background(), spec, []string{pwHelper}); err != nil {
				t.Fatalf("Init via rclone.program=%q failed: %#v", rcloneWrapped, err)
			}
		})
	}
}
