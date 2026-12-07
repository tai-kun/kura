//declscope:namespace cli

package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/adapter/store"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/scanner"
)

// TestBugHunt_CLI_DiagBlocksPrivateDataDir reproduces a wiring bug in main.go where
// cli.App is constructed without DataDir: plat.Paths.DataDir, allowing `kura diag --out`
// to write diagnostic ZIP bundles directly into Kura's private DataDir on Linux and Windows.
func TestBugHunt_CLI_DiagBlocksPrivateDataDir(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("on darwin ConfigDir and DataDir are identical, so ConfigDir masks the missing DataDir wiring")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not found in PATH")
	}

	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	dir := t.TempDir()
	binName := "kura-headless"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(dir, binName)
	buildCmd := exec.Command("go", "build", "-tags", "headless", "-o", binPath, ".") //nolint:gosec // builds local repo headless binary in test temp dir
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build -tags headless failed: %v\n%s", err, out)
	}

	cfgBase := filepath.Join(dir, "config")
	dataBase := filepath.Join(dir, "data")
	stateBase := filepath.Join(dir, "state")
	runtimeBase := filepath.Join(dir, "runtime")

	env := append(os.Environ(),
		"XDG_CONFIG_HOME="+cfgBase,
		"XDG_DATA_HOME="+dataBase,
		"XDG_STATE_HOME="+stateBase,
		"XDG_RUNTIME_DIR="+runtimeBase,
		"AppData="+cfgBase,
		"LocalAppData="+dataBase,
	)

	// Kura's private DataDir is <dataBase>/kura on both Linux (XDG_DATA_HOME) and Windows (LocalAppData).
	privateDataDir := filepath.Join(dataBase, "kura")
	forbiddenOut := filepath.Join(privateDataDir, "leaked-diag.zip")

	cmd := exec.Command(binPath, "diag", "--out", forbiddenOut) //nolint:gosec // test-built kura-headless binary
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected `kura diag --out %s` to reject writing inside private DataDir, but it succeeded:\n%s", forbiddenOut, out)
	}
	if _, statErr := os.Stat(forbiddenOut); statErr == nil {
		t.Fatalf("diagnostic ZIP must not be created inside private DataDir: %s", forbiddenOut)
	}
}

// TestBugHunt_Scanner_DoubleStarMultiSegmentMatchesRootLevel reproduces a bug in
// internal/core/scanner/gitignore.go (extractLiteralBounds) where `**/<dir>/<file>`
// extracts a leading "/" into the literal suffix bound ("/<dir>/<file>"), causing
// root-level `<dir>/<file>` matches to fail in both .gitignore and Include rules.
func TestBugHunt_Scanner_DoubleStarMultiSegmentMatchesRootLevel(t *testing.T) {
	root := t.TempDir()

	// Root-level multi-segment paths that must match **/sub/ignored.txt and **/blocked/keep.txt.
	mustWriteFile(t, filepath.Join(root, ".gitignore"), "**/sub/ignored.txt\nblocked/\n")
	mustWriteFile(t, filepath.Join(root, "sub", "ignored.txt"), "should be ignored")
	mustWriteFile(t, filepath.Join(root, "sub", "kept.txt"), "should be kept")
	mustWriteFile(t, filepath.Join(root, "nested", "sub", "ignored.txt"), "nested ignored")
	mustWriteFile(t, filepath.Join(root, "blocked", "keep.txt"), "force included via Include")

	res, err := scanner.New().Scan(context.Background(), domain.SelectionConfig{
		Paths:            []string{root},
		RespectGitignore: true,
		Include:          []string{"**/blocked/keep.txt"},
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	rootIgnored := filepath.Join(root, "sub", "ignored.txt")
	if slices.Contains(res.IncludedFiles, rootIgnored) {
		t.Errorf("expected root-level %q to be excluded by .gitignore pattern `**/sub/ignored.txt`, but it was included", rootIgnored)
	}

	rootForceIncluded := filepath.Join(root, "blocked", "keep.txt")
	if !slices.Contains(res.IncludedFiles, rootForceIncluded) {
		t.Errorf("expected root-level %q to be force-included by Include pattern `**/blocked/keep.txt`, but it was excluded", rootForceIncluded)
	}
}

// TestBugHunt_SQLiteHistory_QueryRunsOrdersSubsecondNewerThanWholeSecond reproduces a bug in
// internal/adapter/store/sqlite_history.go where started_at is stored with time.RFC3339Nano
// and sorted lexicographically (`ORDER BY started_at DESC`). Because `'Z' (0x5A) > '.' (0x2E)`,
// an earlier whole-second timestamp sorts after a strictly later sub-second timestamp.
func TestBugHunt_SQLiteHistory_QueryRunsOrdersSubsecondNewerThanWholeSecond(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "history.db")
	st, err := store.NewSQLiteHistoryStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("NewSQLiteHistoryStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	olderTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	newerTime := time.Date(2026, 6, 1, 12, 0, 0, 500_000_000, time.UTC)
	olderFin := olderTime.Add(10 * time.Millisecond)
	newerFin := newerTime.Add(10 * time.Millisecond)

	olderRec := domain.RunRecord{
		ID:            "run-older-whole-sec",
		ProfileID:     "p1",
		TargetID:      "local",
		Operation:     domain.RunOpBackup,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusSuccess,
		StartedAt:     olderTime,
		FinishedAt:    &olderFin,
	}
	newerRec := domain.RunRecord{
		ID:            "run-newer-subsec",
		ProfileID:     "p1",
		TargetID:      "local",
		Operation:     domain.RunOpBackup,
		TriggerSource: domain.TriggerManual,
		Status:        domain.RunStatusSuccess,
		StartedAt:     newerTime,
		FinishedAt:    &newerFin,
	}

	if err := st.RecordRun(ctx, olderRec); err != nil {
		t.Fatalf("RecordRun(older): %v", err)
	}
	if err := st.RecordRun(ctx, newerRec); err != nil {
		t.Fatalf("RecordRun(newer): %v", err)
	}

	got, err := st.QueryRuns(ctx, domain.RunFilter{Limit: 10})
	if err != nil {
		t.Fatalf("QueryRuns: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 runs, got %d", len(got))
	}
	if got[0].ID != newerRec.ID {
		t.Fatalf("QueryRuns newest-first violated: got[0]=%s (%s), want %s (%s)",
			got[0].ID, got[0].StartedAt.Format(time.RFC3339Nano),
			newerRec.ID, newerRec.StartedAt.Format(time.RFC3339Nano))
	}
}

// TestBugHunt_TOMLConfig_MultilineStringEndingWithQuoteNotRejectedByDepthGuard reproduces a bug in
// internal/adapter/store/toml_config.go (checkTOMLNestingDepth) where a valid TOML multiline string
// ending with 4 quotes (`"""foo""""`) closes multiline mode on the first 3 quotes and treats the
// 4th quote as opening a single-line string, inverting quote tracking for the rest of the line.
func TestBugHunt_TOMLConfig_MultilineStringEndingWithQuoteNotRejectedByDepthGuard(t *testing.T) {
	// Valid TOML v1.0.0: `"""quote""""` evaluates to `quote"`, followed on the same line by a
	// normal string containing 33 '[' characters (nesting depth is only 1, well below 32).
	brackets := strings.Repeat("[", store.MaxTOMLNestingDepth+1)
	rawProfile := `id = "p1"
name = "Test"
enabled = true

[[targets]]
id = "local"
type = "local"
primary = true
enabled = true
schedule = "hourly"

[targets.selection]
paths = ["/tmp"]
include = ["""quote"""", "` + brackets + `"]
`

	p, err := store.UnmarshalProfileTOML([]byte(rawProfile))
	if err != nil {
		t.Fatalf("UnmarshalProfileTOML rejected valid TOML with 4-quote multiline string: %v", err)
	}
	if len(p.Targets) != 1 || len(p.Targets[0].Selection.Include) != 2 {
		t.Fatalf("unexpected parsed profile targets/include: %+v", p.Targets)
	}
	if p.Targets[0].Selection.Include[0] != `quote"` {
		t.Fatalf("unexpected first include element: got %q, want %q", p.Targets[0].Selection.Include[0], `quote"`)
	}
	if p.Targets[0].Selection.Include[1] != brackets {
		t.Fatalf("unexpected second include element: got %q, want %q", p.Targets[0].Selection.Include[1], brackets)
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
