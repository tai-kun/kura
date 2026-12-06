//declscope:namespace scanner

package scanner

import (
	"fmt"
	"math/rand/v2"
	"path"
	"regexp"
	"strings"
	"testing"
)

type oracleRule struct {
	negated  bool
	dirOnly  bool
	anchored bool
	re       *regexp.Regexp
}

type oracleLayer struct {
	baseRel string
	rules   []oracleRule
}

func compileOracleRule(line string) (oracleRule, bool) {
	line = strings.TrimSuffix(line, "\r")
	if line == "" || line[0] == '#' {
		return oracleRule{}, false
	}
	line = trimUnescapedTrailingSpaces(line)
	if line == "" {
		return oracleRule{}, false
	}
	var negated bool
	if line[0] == '!' {
		negated = true
		line = line[1:]
		if line == "" {
			return oracleRule{}, false
		}
	}
	var dirOnly bool
	if strings.HasSuffix(line, "/") {
		dirOnly = true
		line = strings.TrimSuffix(line, "/")
		if line == "" {
			return oracleRule{}, false
		}
	}
	var anchored bool
	if strings.Contains(line, "/") {
		anchored = true
		line = strings.TrimPrefix(line, "/")
		if line == "" {
			return oracleRule{}, false
		}
	}
	re, err := regexp.Compile("^(?s)" + globToRegex(line) + "$")
	if err != nil {
		return oracleRule{}, false
	}
	return oracleRule{
		negated:  negated,
		dirOnly:  dirOnly,
		anchored: anchored,
		re:       re,
	}, true
}

func oracleIsGitignored(layers []oracleLayer, relPath string, isDir bool) bool {
	ignored := false
	for _, layer := range layers {
		localRel := relPath
		if layer.baseRel != "" {
			localRel = strings.TrimPrefix(relPath, layer.baseRel+"/")
		}
		for _, r := range layer.rules {
			if r.dirOnly && !isDir {
				continue
			}
			target := localRel
			if !r.anchored {
				target = path.Base(localRel)
			}
			if r.re.MatchString(target) {
				ignored = !r.negated
			}
		}
	}
	return ignored
}

func TestIsGitignored_PropertyBasedOracleEquivalence(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(42, 2026))
	patternPool := []string{
		"*.log",
		"!important.log",
		"*.tmp",
		"*.min.js",
		"!vendor.min.js",
		"*.env.local",
		"node_modules/",
		"!node_modules/",
		"build/",
		"build",
		"/root.txt",
		"!/root.txt",
		"docs/*.md",
		"!docs/keep.md",
		"cache/**",
		"!cache/keep.dat",
		"**/secret.key",
		"**/temp/",
		"**/*.iso",
		"a/**/z.txt",
		"item?.txt",
		"char_[ab].txt",
		"neg_[!0-9].txt",
		"npm-debug*",
		"temp-*.ts",
		`\#hash.txt`,
		`\!bang.txt`,
		`space\ `,
		"trimmed   ",
		"*",
		"**",
		"sub/dir/file.txt",
		"sub/dir/",
		"*.a.b.c",
		"foo**bar",
		"[!]]*.log",
	}

	pathPool := []string{
		"app.log",
		"important.log",
		"sub/important.log",
		"sub/app.log",
		"pkg/web/app.min.js",
		"pkg/web/vendor.min.js",
		"pkg/web/.env.local",
		"pkg/web/node_modules",
		"pkg/web/build",
		"root.txt",
		"pkg/root.txt",
		"docs/readme.md",
		"docs/keep.md",
		"docs/nested/readme.md",
		"cache/a.dat",
		"cache/keep.dat",
		"cache/sub/deep.dat",
		"pkg/web/secret.key",
		"secret.key",
		"pkg/web/temp",
		"pkg/web/disk.iso",
		"a/z.txt",
		"a/b/c/z.txt",
		"pkg/web/item1.txt",
		"pkg/web/item12.txt",
		"pkg/web/char_a.txt",
		"pkg/web/char_c.txt",
		"pkg/web/neg_x.txt",
		"pkg/web/neg_5.txt",
		"pkg/web/npm-debug.log",
		"pkg/web/temp-123.ts",
		"pkg/web/#hash.txt",
		"pkg/web/!bang.txt",
		"pkg/web/space ",
		"pkg/web/trimmed",
		"pkg/web/sub/dir/file.txt",
		"pkg/web/sub/dir",
		"pkg/web/x.a.b.c",
		"pkg/web/fooXYZbar",
		"pkg/web/]test.log",
		"pkg/web/a.log",
	}

	var totalChecked, matchedTrue, matchedFalse int

	// Act & Assert
	for trial := range 300 {
		layerBases := []string{"", "pkg", "pkg/web"}
		var fastLayers []gitignoreLayer
		var refLayers []oracleLayer

		for _, base := range layerBases {
			count := 3 + rng.IntN(12)
			rawPatterns := make([]string, count)
			for i := range count {
				rawPatterns[i] = patternPool[rng.IntN(len(patternPool))]
			}
			fastLayers = append(fastLayers, newGitignoreLayer(base, compilePatternList(rawPatterns, true)))
			var oRules []oracleRule
			for _, pat := range rawPatterns {
				if r, ok := compileOracleRule(pat); ok {
					oRules = append(oRules, r)
				}
			}
			refLayers = append(refLayers, oracleLayer{baseRel: base, rules: oRules})
		}

		for _, rel := range pathPool {
			for _, isDir := range []bool{false, true} {
				got := isGitignored(fastLayers, rel, isDir)
				want := oracleIsGitignored(refLayers, rel, isDir)
				totalChecked++
				if got {
					matchedTrue++
				} else {
					matchedFalse++
				}
				if got != want {
					t.Fatalf("trial %d path=%q isDir=%v: fast=%v, oracle=%v", trial, rel, isDir, got, want)
				}
			}
		}
	}

	if totalChecked < 20000 {
		t.Fatalf("expected >= 20000 evaluations, got %d", totalChecked)
	}
	if matchedTrue == 0 || matchedFalse == 0 {
		t.Fatalf("expected both ignored and kept cases, got true=%d false=%d", matchedTrue, matchedFalse)
	}
	_ = fmt.Sprintf("checked=%d", totalChecked)
}
