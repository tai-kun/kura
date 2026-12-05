//declscope:namespace scanner

package scanner

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	maxGitignoreBytes     = 1024 * 1024
	maxGitignoreLines     = 10000
	maxGitignoreLineBytes = 1024
)

type segMatcher struct {
	isDoubleStar bool
	re           *regexp.Regexp
}

type patternRule struct {
	negated     bool
	dirOnly     bool
	anchored    bool
	re          *regexp.Regexp
	segMatchers []segMatcher
}

type gitignoreLayer struct {
	baseRel string
	rules   []patternRule
}

func compilePatternList(patterns []string, allowNegation bool) []patternRule {
	limit := len(patterns)
	if limit > maxGitignoreLines {
		limit = maxGitignoreLines
	}
	rules := make([]patternRule, 0, limit)
	for i := 0; i < limit; i++ {
		line := patterns[i]
		if len(line) > maxGitignoreLineBytes {
			continue
		}
		if rule, ok := parsePatternLine(line, allowNegation); ok {
			rules = append(rules, rule)
		}
	}
	return rules
}

func parseGitignoreFile(filePath string) ([]patternRule, error) {
	info, err := os.Lstat(filePath) //nolint:gosec // user-configured global .gitignore path
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("gitignore is not a regular file")
	}
	if info.Size() > maxGitignoreBytes {
		return nil, fmt.Errorf("gitignore exceeds maximum size")
	}
	f, err := os.Open(filePath) //nolint:gosec // validated regular global .gitignore file
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return parseGitignoreReader(f)
}

func parseGitignoreFromRoot(root *os.Root, relPath string) ([]patternRule, error) {
	osRel := filepath.FromSlash(relPath)
	info, err := root.Lstat(osRel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("gitignore is not a regular file")
	}
	if info.Size() > maxGitignoreBytes {
		return nil, fmt.Errorf("gitignore exceeds maximum size")
	}
	f, err := root.Open(osRel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return parseGitignoreReader(f)
}

func parseGitignoreReader(r io.Reader) ([]patternRule, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxGitignoreBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxGitignoreBytes {
		return nil, fmt.Errorf("gitignore exceeds maximum size")
	}
	lines := strings.Split(string(data), "\n")
	return compilePatternList(lines, true), nil
}

func parsePatternLine(line string, allowNegation bool) (patternRule, bool) {
	line = strings.TrimSuffix(line, "\r")
	if line == "" || line[0] == '#' {
		return patternRule{}, false
	}

	line = trimUnescapedTrailingSpaces(line)
	if line == "" {
		return patternRule{}, false
	}

	var negated bool
	if allowNegation && line[0] == '!' {
		negated = true
		line = line[1:]
		if line == "" {
			return patternRule{}, false
		}
	}

	var dirOnly bool
	if strings.HasSuffix(line, "/") {
		dirOnly = true
		line = strings.TrimSuffix(line, "/")
		if line == "" {
			return patternRule{}, false
		}
	}

	var anchored bool
	if strings.Contains(line, "/") {
		anchored = true
		line = strings.TrimPrefix(line, "/")
		if line == "" {
			return patternRule{}, false
		}
	}

	// (?s) allows wildcard matching on filenames containing newline characters.
	regexStr := "^(?s)" + globToRegex(line) + "$"
	re, err := regexp.Compile(regexStr)
	if err != nil {
		return patternRule{}, false
	}

	var segMatchers []segMatcher
	if anchored {
		segMatchers = compileSegMatchers(line)
	}

	return patternRule{
		negated:     negated,
		dirOnly:     dirOnly,
		anchored:    anchored,
		re:          re,
		segMatchers: segMatchers,
	}, true
}

func trimUnescapedTrailingSpaces(s string) string {
	end := len(s)
	for end > 0 && s[end-1] == ' ' {
		backslashes := 0
		for i := end - 2; i >= 0 && s[i] == '\\'; i-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			break
		}
		end--
	}
	return s[:end]
}

func compileSegMatchers(pattern string) []segMatcher {
	parts := strings.Split(pattern, "/")
	matchers := make([]segMatcher, 0, len(parts))
	for _, part := range parts {
		if part == "**" {
			matchers = append(matchers, segMatcher{isDoubleStar: true})
			continue
		}
		re, err := regexp.Compile("^(?s)" + globToRegex(part) + "$")
		if err != nil {
			matchers = append(matchers, segMatcher{re: regexp.MustCompile("a^")})
			continue
		}
		matchers = append(matchers, segMatcher{re: re})
	}
	return matchers
}

func globToRegex(pattern string) string {
	if pattern == "**" {
		return ".*"
	}

	var b strings.Builder
	n := len(pattern)
	for i := 0; i < n; {
		if pattern[i] == '\\' {
			if i+1 < n {
				b.WriteString(regexp.QuoteMeta(string(pattern[i+1])))
				i += 2
			} else {
				b.WriteString(regexp.QuoteMeta("\\"))
				i++
			}
			continue
		}

		if pattern[i] == '/' {
			if strings.HasPrefix(pattern[i:], "/**/") {
				b.WriteString("/(?:.+/)?")
				i += 4
				continue
			}
			if pattern[i:] == "/**" {
				b.WriteString("/.+")
				i += 3
				continue
			}
			b.WriteByte('/')
			i++
			continue
		}

		if pattern[i] == '*' {
			if i+1 < n && pattern[i+1] == '*' {
				if (i == 0 || pattern[i-1] == '/') && strings.HasPrefix(pattern[i:], "**/") {
					b.WriteString("(?:.+/)?")
					i += 3
					continue
				}
				b.WriteString("[^/]*")
				i += 2
				continue
			}
			b.WriteString("[^/]*")
			i++
			continue
		}

		if pattern[i] == '?' {
			b.WriteString("[^/]")
			i++
			continue
		}

		if pattern[i] == '[' {
			classExpr, nextIdx, ok := parseCharClass(pattern, i)
			if ok {
				b.WriteString(classExpr)
				i = nextIdx
				continue
			}
			b.WriteString(`\[`)
			i++
			continue
		}

		b.WriteString(regexp.QuoteMeta(string(pattern[i])))
		i++
	}
	return b.String()
}

func parseCharClass(pattern string, start int) (string, int, bool) {
	n := len(pattern)
	j := start + 1
	if j >= n {
		return "", 0, false
	}

	negated := false
	if pattern[j] == '!' || pattern[j] == '^' {
		negated = true
		j++
	}
	contentStart := j
	if j < n && pattern[j] == ']' {
		j++
	}

	for j < n {
		if pattern[j] == '\\' && j+1 < n {
			j += 2
			continue
		}
		if pattern[j] == ']' {
			inner := escapeCharClassInner(pattern[contentStart:j])
			if inner == "" {
				return "", 0, false
			}
			if negated {
				return "[^/" + inner + "]", j + 1, true
			}
			return "[" + inner + "]", j + 1, true
		}
		j++
	}
	return "", 0, false
}

func escapeCharClassInner(inner string) string {
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		switch c {
		case '\\':
			if i+1 < len(inner) {
				next := inner[i+1]
				b.WriteByte('\\')
				b.WriteByte(next)
				i++
			} else {
				b.WriteString(`\\`)
			}
		case ']':
			b.WriteString(`\]`)
		case '[':
			b.WriteString(`\[`)
		case '^':
			if i == 0 {
				b.WriteString(`\^`)
			} else {
				b.WriteByte('^')
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (r patternRule) matches(relPath string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	if !r.anchored {
		return r.re.MatchString(path.Base(relPath))
	}
	return r.re.MatchString(relPath)
}

func (r patternRule) canMatchDescendant(dirRel string) bool {
	if !r.anchored {
		return true
	}
	dirSegs := strings.Split(dirRel, "/")
	for i, seg := range dirSegs {
		if i >= len(r.segMatchers) {
			return false
		}
		if r.segMatchers[i].isDoubleStar {
			return true
		}
		if !r.segMatchers[i].re.MatchString(seg) {
			return false
		}
	}
	return len(r.segMatchers) > len(dirSegs)
}

func matchesAnyRule(rules []patternRule, relPath string, isDir bool) bool {
	for _, r := range rules {
		if r.matches(relPath, isDir) {
			return true
		}
	}
	return false
}

func anyRuleCanMatchDescendant(rules []patternRule, dirRel string) bool {
	for _, r := range rules {
		if r.canMatchDescendant(dirRel) {
			return true
		}
	}
	return false
}

func isGitignored(layers []gitignoreLayer, relPath string, isDir bool) bool {
	ignored := false
	for _, layer := range layers {
		localRel := relPath
		if layer.baseRel != "" {
			localRel = strings.TrimPrefix(relPath, layer.baseRel+"/")
		}
		for _, rule := range layer.rules {
			if rule.matches(localRel, isDir) {
				ignored = !rule.negated
			}
		}
	}
	return ignored
}
