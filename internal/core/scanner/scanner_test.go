package scanner_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/scanner"
)

func writeFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func findNode(nodes []*domain.DryRunTreeNode, targetPath string) *domain.DryRunTreeNode {
	for _, n := range nodes {
		if n.Path == targetPath {
			return n
		}
		if found := findNode(n.Children, targetPath); found != nil {
			return found
		}
	}
	return nil
}

func relPaths(t *testing.T, root string, paths []string) []string {
	t.Helper()
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatalf("rel %s: %v", p, err)
		}
		out = append(out, filepath.ToSlash(rel))
	}
	slices.Sort(out)
	return out
}

func TestScan_BasicTraversalAndTree(t *testing.T) {
	// Arrange
	root := t.TempDir()
	writeFile(t, root, "a.txt", "hello")
	writeFile(t, root, "sub/b.txt", "world!")
	s := scanner.New()
	cfg := domain.SelectionConfig{
		Paths:         []string{root},
		IncludeGitDir: true,
	}

	// Act
	res, err := s.Scan(context.Background(), cfg)

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantFiles := []string{"a.txt", "sub/b.txt"}
	if got := relPaths(t, root, res.IncludedFiles); !slices.Equal(got, wantFiles) {
		t.Fatalf("IncludedFiles = %v, want %v", got, wantFiles)
	}
	if res.TotalBytes != 11 {
		t.Fatalf("TotalBytes = %d, want 11", res.TotalBytes)
	}
	subNode := findNode(res.Tree, filepath.Join(root, "sub"))
	if subNode == nil || !subNode.IsDir || !subNode.Included || subNode.Size != 6 {
		t.Fatalf("unexpected sub node: %+v", subNode)
	}
}

func TestScan_ThreeTierPrecedence(t *testing.T) {
	// Arrange
	root := t.TempDir()
	writeFile(t, root, ".gitignore", strings.Join([]string{
		"*.log",
		".env",
		"ignored_dir/",
	}, "\n"))
	writeFile(t, root, ".env", "SECRET=1")
	writeFile(t, root, "app.log", "log")
	writeFile(t, root, "keep.txt", "ok")
	writeFile(t, root, "disk.iso", "iso")
	writeFile(t, root, "node_modules/pkg/index.js", "js")
	writeFile(t, root, "ignored_dir/skip.txt", "skip")
	writeFile(t, root, "ignored_dir/.env", "NESTED=1")
	writeFile(t, root, "ignored_dir/sub/.env.local", "LOCAL=1")
	writeFile(t, root, "excluded_dir/skip.tmp", "tmp")
	writeFile(t, root, "excluded_dir/.env", "OVERRIDE=1")

	s := scanner.New()
	cfg := domain.SelectionConfig{
		Paths:            []string{root},
		RespectGitignore: true,
		IncludeGitDir:    true,
		Include:          []string{"**/.env", "**/.env.local"},
		Exclude:          []string{"**/node_modules/", "**/*.iso", "excluded_dir/"},
	}

	// Act
	res, err := s.Scan(context.Background(), cfg)

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantFiles := []string{
		".env",
		".gitignore",
		"excluded_dir/.env",
		"ignored_dir/.env",
		"ignored_dir/sub/.env.local",
		"keep.txt",
	}
	if got := relPaths(t, root, res.IncludedFiles); !slices.Equal(got, wantFiles) {
		t.Fatalf("IncludedFiles = %v, want %v", got, wantFiles)
	}

	envNode := findNode(res.Tree, filepath.Join(root, "ignored_dir", ".env"))
	if envNode == nil || !envNode.Included || envNode.Reason != scanner.ReasonInclude {
		t.Fatalf("expected ignored_dir/.env to be included with reason include, got %+v", envNode)
	}
	isoNode := findNode(res.Tree, filepath.Join(root, "disk.iso"))
	if isoNode == nil || isoNode.Included || isoNode.Reason != scanner.ReasonExclude {
		t.Fatalf("expected disk.iso to be excluded with reason exclude, got %+v", isoNode)
	}
	logNode := findNode(res.Tree, filepath.Join(root, "app.log"))
	if logNode == nil || logNode.Included || logNode.Reason != scanner.ReasonGitignore {
		t.Fatalf("expected app.log to be excluded with reason gitignore, got %+v", logNode)
	}
}

func TestScan_GitignoreFullSyntax(t *testing.T) {
	// Arrange
	root := t.TempDir()
	writeFile(t, root, ".gitignore", strings.Join([]string{
		"# comment line",
		"",
		"*.log",
		"!important.log",
		"build/",
		"/root_only.txt",
		"docs/*.md",
		"a/**/z.txt",
		"cache/**",
		"item?.txt",
		"char_[ab].txt",
		"neg_[!0-9].txt",
		`\#hash.txt`,
		`\!bang.txt`,
		`space\ `,
		"trimmed   ",
	}, "\n"))

	writeFile(t, root, "debug.log", "x")
	writeFile(t, root, "important.log", "x")
	writeFile(t, root, "build/out.bin", "x")
	writeFile(t, root, "sub/build", "file-named-build")
	writeFile(t, root, "root_only.txt", "x")
	writeFile(t, root, "sub/root_only.txt", "x")
	writeFile(t, root, "docs/a.md", "x")
	writeFile(t, root, "docs/nested/b.md", "x")
	writeFile(t, root, "a/z.txt", "x")
	writeFile(t, root, "a/x/y/z.txt", "x")
	writeFile(t, root, "cache/file.dat", "x")
	writeFile(t, root, "item1.txt", "x")
	writeFile(t, root, "item12.txt", "x")
	writeFile(t, root, "char_a.txt", "x")
	writeFile(t, root, "char_c.txt", "x")
	writeFile(t, root, "neg_x.txt", "x")
	writeFile(t, root, "neg_5.txt", "x")
	writeFile(t, root, "#hash.txt", "x")
	writeFile(t, root, "!bang.txt", "x")
	if runtime.GOOS != "windows" {
		writeFile(t, root, "space ", "x")
	}
	writeFile(t, root, "trimmed", "x")
	writeFile(t, root, "sub/.gitignore", "!debug.log\nlocal.tmp\n")
	writeFile(t, root, "sub/debug.log", "re-included by child gitignore")
	writeFile(t, root, "sub/local.tmp", "excluded by child gitignore")

	s := scanner.New()
	cfg := domain.SelectionConfig{
		Paths:            []string{root},
		RespectGitignore: true,
		IncludeGitDir:    true,
	}

	// Act
	res, err := s.Scan(context.Background(), cfg)

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantFiles := []string{
		".gitignore",
		"char_c.txt",
		"docs/nested/b.md",
		"important.log",
		"item12.txt",
		"neg_5.txt",
		"sub/.gitignore",
		"sub/build",
		"sub/debug.log",
		"sub/root_only.txt",
	}
	if got := relPaths(t, root, res.IncludedFiles); !slices.Equal(got, wantFiles) {
		t.Fatalf("IncludedFiles = %v, want %v", got, wantFiles)
	}
}

func TestScan_GitDirToggleAndGlobalGitignore(t *testing.T) {
	// Arrange
	root := t.TempDir()
	globalIgnore := filepath.Join(t.TempDir(), "global_ignore")
	if err := os.WriteFile(globalIgnore, []byte("*.swp\n"), 0o644); err != nil {
		t.Fatalf("write global ignore: %v", err)
	}
	writeFile(t, root, ".git/HEAD", "ref: refs/heads/main\n")
	writeFile(t, root, "note.swp", "swap")
	writeFile(t, root, "main.go", "package main\n")

	s := scanner.New(scanner.WithGlobalGitignorePath(globalIgnore))

	// Act
	resDefault, err := s.Scan(context.Background(), domain.SelectionConfig{
		Paths:              []string{root},
		RespectGitignore:   true,
		IncludeGitDir:      true,
		UseGlobalGitignore: false,
	})
	resStrict, err2 := s.Scan(context.Background(), domain.SelectionConfig{
		Paths:              []string{root},
		RespectGitignore:   true,
		IncludeGitDir:      false,
		UseGlobalGitignore: true,
	})

	// Assert
	if err != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err, err2)
	}
	wantDefault := []string{".git/HEAD", "main.go", "note.swp"}
	if got := relPaths(t, root, resDefault.IncludedFiles); !slices.Equal(got, wantDefault) {
		t.Fatalf("default IncludedFiles = %v, want %v", got, wantDefault)
	}
	wantStrict := []string{"main.go"}
	if got := relPaths(t, root, resStrict.IncludedFiles); !slices.Equal(got, wantStrict) {
		t.Fatalf("strict IncludedFiles = %v, want %v", got, wantStrict)
	}
}

func TestScan_SymlinksPreservedWithoutLoopsAndSpecialChars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires elevated privileges on Windows")
	}

	// Arrange
	root := t.TempDir()
	writeFile(t, root, "日本語 (folder)/file with spaces #1.txt", "data")
	if err := os.Symlink(root, filepath.Join(root, "loop_link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	s := scanner.New()

	// Act
	res, err := s.Scan(context.Background(), domain.SelectionConfig{
		Paths:         []string{root},
		IncludeGitDir: true,
	})

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantFiles := []string{"loop_link", "日本語 (folder)/file with spaces #1.txt"}
	if got := relPaths(t, root, res.IncludedFiles); !slices.Equal(got, wantFiles) {
		t.Fatalf("IncludedFiles = %v, want %v", got, wantFiles)
	}
}

func TestScan_ContextCanceledAndMissingPathSkipped(t *testing.T) {
	// Arrange
	s := scanner.New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	_, cancelErr := s.Scan(ctx, domain.SelectionConfig{Paths: []string{t.TempDir()}})
	missingRes, missingErr := s.Scan(context.Background(), domain.SelectionConfig{
		Paths: []string{filepath.Join(t.TempDir(), "does-not-exist")},
	})

	// Assert
	if !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", cancelErr)
	}
	if missingErr != nil {
		t.Fatalf("missing path should be skipped, got error: %v", missingErr)
	}
	if len(missingRes.SkippedPaths) != 1 {
		t.Fatalf("expected 1 skipped path, got %v", missingRes.SkippedPaths)
	}
}

func TestScanner_IgnoresSymlinkGitignoreAndHandlesCharClass(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	outside := filepath.Join(tmp, "outside-ignore")
	if err := os.WriteFile(outside, []byte("*.txt\n"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	rootDir := filepath.Join(tmp, "project")
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(rootDir, ".gitignore")); err != nil {
		t.Fatalf("symlink .gitignore: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "keep.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("write keep.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "a.log"), []byte("log"), 0o644); err != nil {
		t.Fatalf("write a.log: %v", err)
	}

	sc := scanner.New()

	// Act
	res, err := sc.Scan(context.Background(), domain.SelectionConfig{
		Paths:            []string{rootDir},
		RespectGitignore: true,
		Exclude:          []string{"[!]]*.log"},
	})

	// Assert
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	foundKeep := false
	for _, f := range res.IncludedFiles {
		if filepath.Base(f) == "keep.txt" {
			foundKeep = true
		}
		if filepath.Base(f) == "a.log" {
			t.Fatalf("expected a.log to be excluded by [!]]*.log")
		}
	}
	if !foundKeep {
		t.Fatalf("expected keep.txt to remain included when .gitignore is a symlink")
	}
}

func TestScanner_ExpandsLeadingTildePath(t *testing.T) {
	// Arrange
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	docsDir := filepath.Join(fakeHome, "Documents")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	filePath := filepath.Join(docsDir, "note.txt")
	if err := os.WriteFile(filePath, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	sc := scanner.New()

	// Act
	res, err := sc.Scan(context.Background(), domain.SelectionConfig{
		Paths: []string{"~/Documents"},
	})

	// Assert
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(res.IncludedFiles) != 1 || res.IncludedFiles[0] != filePath {
		t.Fatalf("expected [%q], got %v", filePath, res.IncludedFiles)
	}
}

func TestScan_MaxDepthLimit(t *testing.T) {
	// Arrange
	root := t.TempDir()
	cur := root
	for i := range 260 {
		cur = filepath.Join(cur, fmt.Sprintf("d%d", i%10))
	}
	if err := os.MkdirAll(cur, 0o755); err != nil {
		t.Fatalf("mkdir deep tree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cur, "deep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write deep.txt: %v", err)
	}
	sc := scanner.New()

	// Act
	res, err := sc.Scan(context.Background(), domain.SelectionConfig{
		Paths:         []string{root},
		IncludeGitDir: true,
	})

	// Assert
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(res.SkippedPaths) == 0 {
		t.Fatalf("expected paths beyond maxScanDepth to be recorded in SkippedPaths")
	}
	if len(res.SkippedDetails) == 0 || !strings.Contains(res.SkippedDetails[0].Reason, "maximum scan depth") {
		t.Fatalf("expected SkippedDetails to include max depth reason, got %+v", res.SkippedDetails)
	}
	if len(res.IncludedFiles) != 0 {
		t.Fatalf("expected deep.txt beyond maxScanDepth to be skipped, got %v", res.IncludedFiles)
	}
}

func TestScan_PropertyBasedPatternInvariants(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(7, 99))
	patterns := []string{
		"*.log", "!keep.log", "*.tmp", "build/", "/root.txt",
		"docs/*.md", "a/**/z.txt", "cache/**", "item?.txt",
		"char_[ab].txt", "neg_[!0-9].txt", "*.min.js",
	}
	files := []string{
		"app.log", "keep.log", "temp.tmp", "build/out.bin", "root.txt",
		"sub/root.txt", "docs/a.md", "docs/sub/b.md", "a/x/z.txt",
		"cache/item.dat", "item1.txt", "char_a.txt", "neg_x.txt",
		"bundle.min.js", "sub/.env", "main.go",
	}

	sc := scanner.New()
	var trialsChecked, includeOverrides int

	// Act & Assert
	for trial := range 30 {
		root := t.TempDir()
		nRules := 3 + rng.IntN(7)
		chosen := make([]string, nRules)
		for i := range nRules {
			chosen[i] = patterns[rng.IntN(len(patterns))]
		}
		writeFile(t, root, ".gitignore", strings.Join(chosen, "\n"))
		for _, f := range files {
			writeFile(t, root, f, "payload")
		}

		res, err := sc.Scan(context.Background(), domain.SelectionConfig{
			Paths:            []string{root},
			RespectGitignore: true,
			IncludeGitDir:    true,
			Include:          []string{"**/.env"},
			Exclude:          []string{"*.tmp"},
		})
		if err != nil {
			t.Fatalf("trial %d Scan failed: %v", trial, err)
		}
		trialsChecked++

		got := relPaths(t, root, res.IncludedFiles)
		seen := make(map[string]bool, len(got))
		for _, p := range got {
			if seen[p] {
				t.Fatalf("trial %d duplicate included file %q", trial, p)
			}
			seen[p] = true
			if strings.HasSuffix(p, ".tmp") {
				t.Fatalf("trial %d excluded .tmp file was included: %q", trial, p)
			}
		}
		if !seen["sub/.env"] {
			t.Fatalf("trial %d Tier 1 include **/.env must always be included", trial)
		}
		includeOverrides++
	}

	if trialsChecked != 30 || includeOverrides != 30 {
		t.Fatalf("unexpected trial counts: checked=%d overrides=%d", trialsChecked, includeOverrides)
	}
}

func TestScan_SkippedDetailsRecordMissingPathAndReason(t *testing.T) {
	// Arrange
	root := t.TempDir()
	writeFile(t, root, "ok.txt", "hello")
	missingPath := filepath.Join(root, "does-not-exist")
	sc := scanner.New()

	// Act
	res, err := sc.Scan(context.Background(), domain.SelectionConfig{
		Paths:         []string{root, missingPath},
		IncludeGitDir: true,
	})

	// Assert
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(res.SkippedPaths) != 1 || res.SkippedPaths[0] != missingPath {
		t.Fatalf("expected SkippedPaths=[%q], got %v", missingPath, res.SkippedPaths)
	}
	if len(res.SkippedDetails) != 1 {
		t.Fatalf("expected 1 SkippedDetail, got %+v", res.SkippedDetails)
	}
	if res.SkippedDetails[0].Path != missingPath || strings.TrimSpace(res.SkippedDetails[0].Reason) == "" {
		t.Fatalf("expected SkippedDetail with path and reason, got %+v", res.SkippedDetails[0])
	}
}
