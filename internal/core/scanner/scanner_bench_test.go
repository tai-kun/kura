//declscope:namespace scanner

package scanner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func buildBenchGitignoreLayers() []gitignoreLayer {
	rootPatterns := []string{
		"node_modules/",
		".DS_Store",
		"Thumbs.db",
		"dist/",
		"build/",
		"out/",
		"coverage/",
		"vendor/",
		"target/",
		".venv/",
		"__pycache__/",
		".pytest_cache/",
		".mypy_cache/",
		".idea/",
		".vscode/",
		".gradle/",
		".next/",
		".nuxt/",
		".turbo/",
		".cache/",
		"*.log",
		"*.tmp",
		"*.temp",
		"*.swp",
		"*.swo",
		"*.bak",
		"*.orig",
		"*.rej",
		"*.pyc",
		"*.pyo",
		"*.class",
		"*.o",
		"*.a",
		"*.so",
		"*.dylib",
		"*.dll",
		"*.exe",
		"*.map",
		"*.min.js",
		"*.min.css",
		"*.pid",
		"*.seed",
		"*.lock",
		"*.sqlite",
		"*.db-wal",
		"*.db-shm",
		"!important.log",
		"!go.lock",
		"/root-only.txt",
		"/secret/",
		"docs/*.md",
		"assets/generated/",
		"tmp/cache/",
		"logs/archive/",
		"a/**/z.txt",
		"cache/**",
		"item?.txt",
		"char_[ab].txt",
		"neg_[!0-9].txt",
		"*.generated.go",
	}

	pkgPatterns := []string{
		"storybook-static/",
		".storybook-cache/",
		"*.tsbuildinfo",
		"*.snap",
		"*.chunk.js",
		"*.bundle.js",
		"*.hot-update.js",
		"*.hot-update.json",
		"*.eslintcache",
		"*.stylelintcache",
		"public/build/",
		"src/generated/",
		"dist-ssr/",
		"playwright-report/",
		"test-results/",
		"blob-report/",
		"!keep.snap",
		"!src/generated/index.ts",
		"*.local",
		"*.env.local",
		"*.env.development.local",
		"*.env.test.local",
		"*.env.production.local",
		"*.tgz",
		"npm-debug.log*",
	}

	srcPatterns := []string{
		"*.draft.ts",
		"*.draft.tsx",
		"*.wip",
		"scratch/",
		"fixtures/large/",
		"__snapshots__/",
		"*.test.snap",
		"*.mock.json",
		"debug.json",
		"trace.json",
		"profile.cpu",
		"heap.prof",
		"!keep.wip",
		"temp-*.ts",
		"gen_[0-9].ts",
	}

	return []gitignoreLayer{
		newGitignoreLayer("", compilePatternList(rootPatterns, true)),
		newGitignoreLayer("packages/web", compilePatternList(pkgPatterns, true)),
		newGitignoreLayer("packages/web/src", compilePatternList(srcPatterns, true)),
	}
}

type benchPathCase struct {
	rel   string
	isDir bool
}

func buildBenchPaths() []benchPathCase {
	return []benchPathCase{
		{"packages/web/src/components/Button.tsx", false},
		{"packages/web/src/components/Modal.tsx", false},
		{"packages/web/src/hooks/useBackup.ts", false},
		{"packages/web/src/pages/Dashboard.tsx", false},
		{"packages/web/src/utils/format.ts", false},
		{"packages/web/src/styles/theme.css", false},
		{"packages/web/src/app.log", false},
		{"packages/web/src/important.log", false},
		{"packages/web/src/temp.tmp", false},
		{"packages/web/src/Button.draft.ts", false},
		{"packages/web/src/keep.wip", false},
		{"packages/web/src/other.wip", false},
		{"packages/web/src/debug.json", false},
		{"packages/web/src/config.json", false},
		{"packages/web/src/gen_3.ts", false},
		{"packages/web/src/gen_x.ts", false},
		{"packages/web/src/scratch", true},
		{"packages/web/src/components", true},
		{"packages/web/src/generated/types.ts", false},
		{"packages/web/src/generated/index.ts", false},
		{"packages/web/src/test.snap", false},
		{"packages/web/src/keep.snap", false},
		{"packages/web/src/bundle.chunk.js", false},
		{"packages/web/src/main.ts", false},
		{"packages/web/src/index.tsx", false},
		{"packages/web/src/api/client.ts", false},
		{"packages/web/src/api/schema.ts", false},
		{"packages/web/src/store/state.ts", false},
		{"packages/web/src/store/actions.ts", false},
		{"packages/web/src/assets/logo.svg", false},
		{"packages/web/src/assets/icon.png", false},
		{"packages/web/src/i18n/en.json", false},
		{"packages/web/src/i18n/ja.json", false},
		{"packages/web/src/node_modules", true},
		{"packages/web/src/.DS_Store", false},
		{"packages/web/src/build", true},
		{"packages/web/src/build.ts", false},
		{"packages/web/src/a/b/c/z.txt", false},
		{"packages/web/src/item1.txt", false},
		{"packages/web/src/item12.txt", false},
		{"packages/web/src/char_a.txt", false},
		{"packages/web/src/char_c.txt", false},
		{"packages/web/src/neg_x.txt", false},
		{"packages/web/src/neg_5.txt", false},
		{"packages/web/src/lib.so", false},
		{"packages/web/src/app.min.js", false},
		{"packages/web/src/README.md", false},
		{"packages/web/src/Makefile", false},
		{"packages/web/src/Dockerfile", false},
		{"packages/web/src/package.json", false},
	}
}

func BenchmarkIsGitignored(b *testing.B) {
	layers := buildBenchGitignoreLayers()
	paths := buildBenchPaths()
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for range b.N {
		for _, p := range paths {
			sink = isGitignored(layers, p.rel, p.isDir)
		}
	}
	_ = sink
}

func writeBenchFile(b *testing.B, root, rel, content string) {
	b.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		b.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		b.Fatalf("write %s: %v", full, err)
	}
}

func BenchmarkScanTree(b *testing.B) {
	root := b.TempDir()
	writeBenchFile(b, root, ".gitignore", strings.Join([]string{
		"*.log",
		"*.tmp",
		"*.bak",
		"*.swp",
		"*.pyc",
		"*.o",
		"*.so",
		"*.map",
		"dist/",
		"build/",
		"coverage/",
		"node_modules/",
		"!important.log",
		"/root-only.tmp",
		"docs/*.draft.md",
		"cache/**",
	}, "\n"))

	for pkg := range 10 {
		pkgDir := fmt.Sprintf("pkg%02d", pkg)
		if pkg%3 == 0 {
			writeBenchFile(b, root, pkgDir+"/.gitignore", "*.local\n*.generated.go\n!keep.local\n")
		}
		for sub := range 6 {
			subDir := fmt.Sprintf("%s/sub%02d", pkgDir, sub)
			for f := range 35 {
				var name string
				switch f % 7 {
				case 0:
					name = fmt.Sprintf("file_%02d.go", f)
				case 1:
					name = fmt.Sprintf("file_%02d.ts", f)
				case 2:
					name = fmt.Sprintf("file_%02d.log", f)
				case 3:
					name = fmt.Sprintf("file_%02d.tmp", f)
				case 4:
					name = fmt.Sprintf("file_%02d.txt", f)
				case 5:
					name = fmt.Sprintf("file_%02d.json", f)
				default:
					name = fmt.Sprintf("file_%02d.local", f)
				}
				writeBenchFile(b, root, subDir+"/"+name, "benchmark content payload")
			}
		}
		writeBenchFile(b, root, pkgDir+"/dist/bundle.js", "ignored bundle")
		writeBenchFile(b, root, pkgDir+"/dist/bundle.js.map", "ignored map")
		writeBenchFile(b, root, pkgDir+"/node_modules/dep/index.js", "excluded dep")
		writeBenchFile(b, root, pkgDir+"/important.log", "kept log")
		writeBenchFile(b, root, pkgDir+"/.env", "SECRET=1")
	}

	sc := New()
	cfg := domain.SelectionConfig{
		Paths:            []string{root},
		RespectGitignore: true,
		IncludeGitDir:    false,
		Include:          []string{"**/.env"},
		Exclude:          []string{"**/node_modules/", "**/*.iso"},
	}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		res, err := sc.Scan(ctx, cfg)
		if err != nil {
			b.Fatalf("Scan failed: %v", err)
		}
		if len(res.IncludedFiles) == 0 {
			b.Fatalf("expected non-empty IncludedFiles")
		}
	}
}
