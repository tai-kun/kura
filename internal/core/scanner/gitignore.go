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
	"unicode/utf8"
)

const (
	maxGitignoreBytes     = 1024 * 1024
	maxGitignoreLines     = 10000
	maxGitignoreLineBytes = 1024
)

type ruleKind uint8

const (
	ruleKindRegexp ruleKind = iota
	ruleKindAny
	ruleKindLiteral
	ruleKindSuffix
	ruleKindPrefix
	ruleKindPrefixSuffix
	ruleKindSingleClass
	ruleKindPathPrefix
	ruleKindDoubleStarLiteral
	ruleKindDoubleStarSuffix
	ruleKindAnchoredStar
)

type segMatcher struct {
	isDoubleStar bool
	hasLiteral   bool
	literal      string
	re           *regexp.Regexp
}

type patternRule struct {
	kind          ruleKind
	negated       bool
	dirOnly       bool
	anchored      bool
	matchNonASCII bool
	lit           string
	lit2          string
	asciiMask     [2]uint64
	re            *regexp.Regexp
	segMatchers   []segMatcher
}

type indexedRule struct {
	idx  int
	rule patternRule
}

type idxPair struct {
	anyIdx int
	dirIdx int
}

type extBucket struct {
	anyIdx int
	dirIdx int
	extra  []indexedRule
}

func fastStrBit64(s string) uint64 {
	n := len(s)
	if n == 0 {
		return 1
	}
	h := uint32(s[0]) | uint32(s[n-1])<<8 | uint32(s[n>>1])<<16 | uint32(s[n>>2])<<24
	h *= 0x9e3779b1
	return uint64(1) << (h >> 26)
}

type gitignoreLayer struct {
	baseRel              string
	basePrefix           string
	rules                []patternRule
	litAnyMask           uint64
	litDirMask           uint64
	litRules             map[string]idxPair
	anchoredLitAnyMask   uint64
	anchoredLitDirMask   uint64
	anchoredLitRules     map[string]idxPair
	extMask              uint64
	extRules             map[string]extBucket
	anchoredSegFirstMask uint64
	anchoredByFirstSeg   map[string][]indexedRule
	prefixAnyFirstMask   uint64
	prefixAnyRules       []indexedRule
	otherAnyRules        []indexedRule
	otherDirRules        []indexedRule
}

func putIdxPair(m map[string]idxPair, key string, idx int, dirOnly bool) map[string]idxPair {
	if m == nil {
		m = make(map[string]idxPair)
	}
	p, ok := m[key]
	if !ok {
		p = idxPair{anyIdx: -1, dirIdx: -1}
	}
	if dirOnly {
		p.dirIdx = idx
	} else {
		p.anyIdx = idx
	}
	m[key] = p
	return m
}

func extractFinalExt(s string) (string, bool) {
	dot := strings.LastIndexByte(s, '.')
	if dot < 0 || dot+1 >= len(s) {
		return "", false
	}
	return s[dot:], true
}

func newGitignoreLayer(baseRel string, rules []patternRule) gitignoreLayer {
	layer := gitignoreLayer{
		baseRel: baseRel,
		rules:   rules,
	}
	if baseRel != "" {
		layer.basePrefix = baseRel + "/"
	}

	for i, r := range rules {
		if r.kind == ruleKindLiteral {
			bit := fastStrBit64(r.lit)
			if !r.anchored {
				layer.litRules = putIdxPair(layer.litRules, r.lit, i, r.dirOnly)
				layer.litDirMask |= bit
				if !r.dirOnly {
					layer.litAnyMask |= bit
				}
			} else {
				layer.anchoredLitRules = putIdxPair(layer.anchoredLitRules, r.lit, i, r.dirOnly)
				layer.anchoredLitDirMask |= bit
				if !r.dirOnly {
					layer.anchoredLitAnyMask |= bit
				}
			}
			continue
		}
		if !r.anchored {
			if r.kind == ruleKindSuffix {
				if finalExt, ok := extractFinalExt(r.lit); ok {
					if layer.extRules == nil {
						layer.extRules = make(map[string]extBucket)
					}
					b, exists := layer.extRules[finalExt]
					if !exists {
						b = extBucket{anyIdx: -1, dirIdx: -1}
					}
					if len(finalExt) == len(r.lit) {
						if r.dirOnly {
							b.dirIdx = i
						} else {
							b.anyIdx = i
						}
					} else {
						b.extra = append(b.extra, indexedRule{idx: i, rule: r})
					}
					layer.extRules[finalExt] = b
					layer.extMask |= fastStrBit64(finalExt)
					continue
				}
			} else if r.kind == ruleKindPrefixSuffix || r.kind == ruleKindSingleClass {
				if finalExt, ok := extractFinalExt(r.lit2); ok {
					if layer.extRules == nil {
						layer.extRules = make(map[string]extBucket)
					}
					b, exists := layer.extRules[finalExt]
					if !exists {
						b = extBucket{anyIdx: -1, dirIdx: -1}
					}
					b.extra = append(b.extra, indexedRule{idx: i, rule: r})
					layer.extRules[finalExt] = b
					layer.extMask |= fastStrBit64(finalExt)
					continue
				}
			} else if r.kind == ruleKindPrefix && !r.dirOnly && len(r.lit) > 0 {
				layer.prefixAnyFirstMask |= uint64(1) << (r.lit[0] & 63)
				layer.prefixAnyRules = append(layer.prefixAnyRules, indexedRule{idx: i, rule: r})
				continue
			}
		} else if len(r.segMatchers) > 0 && r.segMatchers[0].hasLiteral {
			if layer.anchoredByFirstSeg == nil {
				layer.anchoredByFirstSeg = make(map[string][]indexedRule)
			}
			firstSeg := r.segMatchers[0].literal
			if len(firstSeg) > 0 {
				layer.anchoredSegFirstMask |= uint64(1) << (firstSeg[0] & 63)
			}
			layer.anchoredByFirstSeg[firstSeg] = append(layer.anchoredByFirstSeg[firstSeg], indexedRule{idx: i, rule: r})
			continue
		}
		if r.dirOnly {
			layer.otherDirRules = append(layer.otherDirRules, indexedRule{idx: i, rule: r})
		} else {
			layer.otherAnyRules = append(layer.otherAnyRules, indexedRule{idx: i, rule: r})
		}
	}
	return layer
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

	kind, lit, lit2, mask, matchNonASCII, fast := classifyPattern(line, anchored)
	var re *regexp.Regexp
	if !fast {
		// (?s) allows wildcard matching on filenames containing newline characters.
		compiled, err := regexp.Compile("^(?s)" + globToRegex(line) + "$")
		if err != nil {
			return patternRule{}, false
		}
		re = compiled
		kind = ruleKindRegexp
		lit, lit2 = extractLiteralBounds(line)
	}

	var segMatchers []segMatcher
	if anchored {
		segMatchers = compileSegMatchers(line)
	}

	return patternRule{
		kind:          kind,
		negated:       negated,
		dirOnly:       dirOnly,
		anchored:      anchored,
		matchNonASCII: matchNonASCII,
		lit:           lit,
		lit2:          lit2,
		asciiMask:     mask,
		re:            re,
		segMatchers:   segMatchers,
	}, true
}

func unescapeLiteral(s string) (string, bool) {
	if !strings.ContainsAny(s, `*?[\`) {
		return s, true
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' {
			if i+1 < len(s) {
				b.WriteByte(s[i+1])
				i += 2
			} else {
				b.WriteByte('\\')
				i++
			}
			continue
		}
		if c == '*' || c == '?' || c == '[' {
			return "", false
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), true
}

func splitSingleStarRun(s string) (prefix, suffix string, ok bool) {
	starStart := -1
	starEnd := -1
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' {
			if i+1 < len(s) {
				i += 2
			} else {
				i++
			}
			continue
		}
		if c == '?' || c == '[' {
			return "", "", false
		}
		if c == '*' {
			if starStart >= 0 {
				return "", "", false
			}
			starStart = i
			for i < len(s) && s[i] == '*' {
				i++
			}
			starEnd = i
			continue
		}
		i++
	}
	if starStart < 0 {
		return "", "", false
	}
	p, pOK := unescapeLiteral(s[:starStart])
	if !pOK {
		return "", "", false
	}
	suf, sOK := unescapeLiteral(s[starEnd:])
	if !sOK {
		return "", "", false
	}
	return p, suf, true
}

func compileSingleClassPattern(s string) (prefix, suffix string, mask [2]uint64, matchNonASCII, ok bool) {
	var pb, sb strings.Builder
	hasClass := false
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' {
			ch := byte('\\')
			if i+1 < len(s) {
				ch = s[i+1]
				i += 2
			} else {
				i++
			}
			if !hasClass {
				pb.WriteByte(ch)
			} else {
				sb.WriteByte(ch)
			}
			continue
		}
		if c == '*' {
			return "", "", [2]uint64{}, false, false
		}
		if c == '?' {
			if hasClass {
				return "", "", [2]uint64{}, false, false
			}
			hasClass = true
			mask[0] = ^uint64(0) &^ (uint64(1) << '/')
			mask[1] = ^uint64(0)
			matchNonASCII = true
			i++
			continue
		}
		if c == '[' {
			if hasClass {
				return "", "", [2]uint64{}, false, false
			}
			m, nonASCII, nextIdx, parsed := parseASCIICharClass(s, i)
			if !parsed {
				return "", "", [2]uint64{}, false, false
			}
			hasClass = true
			mask = m
			matchNonASCII = nonASCII
			i = nextIdx
			continue
		}
		if !hasClass {
			pb.WriteByte(c)
		} else {
			sb.WriteByte(c)
		}
		i++
	}
	if !hasClass {
		return "", "", [2]uint64{}, false, false
	}
	return pb.String(), sb.String(), mask, matchNonASCII, true
}

func parseASCIICharClass(pattern string, start int) ([2]uint64, bool, int, bool) {
	n := len(pattern)
	j := start + 1
	if j >= n {
		return [2]uint64{}, false, 0, false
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
	end := -1
	for j < n {
		if pattern[j] == '\\' && j+1 < n {
			j += 2
			continue
		}
		if pattern[j] == ']' {
			end = j
			break
		}
		j++
	}
	if end < 0 || end == contentStart {
		return [2]uint64{}, false, 0, false
	}

	var mask [2]uint64
	setBit := func(b byte) {
		mask[b>>6] |= uint64(1) << (b & 63)
	}
	readChar := func(idx int) (byte, int, bool) {
		if idx >= end {
			return 0, idx, false
		}
		if pattern[idx] == '\\' && idx+1 < end {
			c := pattern[idx+1]
			if c >= 0x80 {
				return 0, idx, false
			}
			return c, idx + 2, true
		}
		c := pattern[idx]
		if c >= 0x80 {
			return 0, idx, false
		}
		return c, idx + 1, true
	}

	for k := contentStart; k < end; {
		lo, nextK, ok := readChar(k)
		if !ok {
			return [2]uint64{}, false, 0, false
		}
		if nextK+1 < end && pattern[nextK] == '-' {
			hi, afterHi, hiOK := readChar(nextK + 1)
			if !hiOK || lo > hi {
				return [2]uint64{}, false, 0, false
			}
			for ch := lo; ; ch++ {
				setBit(ch)
				if ch == hi {
					break
				}
			}
			k = afterHi
			continue
		}
		setBit(lo)
		k = nextK
	}

	if negated {
		mask[0] = ^mask[0] &^ (uint64(1) << '/')
		mask[1] = ^mask[1]
		return mask, true, end + 1, true
	}
	return mask, false, end + 1, true
}

func extractLiteralBounds(pattern string) (prefix, suffix string) {
	var pb strings.Builder
	for i := 0; i < len(pattern); {
		c := pattern[i]
		if c == '\\' {
			if i+1 < len(pattern) {
				pb.WriteByte(pattern[i+1])
				i += 2
			} else {
				pb.WriteByte('\\')
				i++
			}
			continue
		}
		if c == '*' || c == '?' || c == '[' {
			break
		}
		pb.WriteByte(c)
		i++
	}
	prefix = pb.String()

	lastMeta := strings.LastIndexAny(pattern, "*?[]\\")
	if lastMeta >= 0 && lastMeta+1 < len(pattern) {
		suffix = pattern[lastMeta+1:]
		if pattern[lastMeta] == '*' && lastMeta > 0 && pattern[lastMeta-1] == '*' && strings.HasPrefix(suffix, "/") {
			suffix = suffix[1:]
		}
	}
	return prefix, suffix
}

func classifyPattern(line string, anchored bool) (ruleKind, string, string, [2]uint64, bool, bool) {
	if lit, ok := unescapeLiteral(line); ok {
		return ruleKindLiteral, lit, "", [2]uint64{}, false, true
	}

	if !anchored {
		if prefix, suffix, ok := splitSingleStarRun(line); ok {
			switch {
			case prefix == "" && suffix == "":
				return ruleKindAny, "", "", [2]uint64{}, false, true
			case prefix == "":
				return ruleKindSuffix, suffix, "", [2]uint64{}, false, true
			case suffix == "":
				return ruleKindPrefix, prefix, "", [2]uint64{}, false, true
			default:
				return ruleKindPrefixSuffix, prefix, suffix, [2]uint64{}, false, true
			}
		}
		if prefix, suffix, mask, nonASCII, ok := compileSingleClassPattern(line); ok {
			return ruleKindSingleClass, prefix, suffix, mask, nonASCII, true
		}
		return ruleKindRegexp, "", "", [2]uint64{}, false, false
	}

	if line == "**" {
		return ruleKindAny, "", "", [2]uint64{}, false, true
	}
	if strings.HasSuffix(line, "/**") {
		if prefix, ok := unescapeLiteral(line[:len(line)-3]); ok && prefix != "" {
			return ruleKindPathPrefix, prefix + "/", "", [2]uint64{}, false, true
		}
	}
	if strings.HasPrefix(line, "**/") {
		rest := line[3:]
		if !strings.Contains(rest, "/") {
			if lit, ok := unescapeLiteral(rest); ok {
				return ruleKindDoubleStarLiteral, lit, "", [2]uint64{}, false, true
			}
			if prefix, suffix, ok := splitSingleStarRun(rest); ok && prefix == "" && suffix != "" {
				return ruleKindDoubleStarSuffix, suffix, "", [2]uint64{}, false, true
			}
		}
	}
	if !strings.Contains(line, "**") {
		if prefix, suffix, ok := splitSingleStarRun(line); ok {
			return ruleKindAnchoredStar, prefix, suffix, [2]uint64{}, false, true
		}
	}
	return ruleKindRegexp, "", "", [2]uint64{}, false, false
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
		if lit, ok := unescapeLiteral(part); ok {
			matchers = append(matchers, segMatcher{hasLiteral: true, literal: lit})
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

func fastBase(p string) string {
	if len(p) > 0 && p[len(p)-1] == '/' {
		return path.Base(p)
	}
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func fastFirstSeg(p string) string {
	if i := strings.IndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return p
}

func (r *patternRule) matchesWithBase(localRel, baseName string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	target := localRel
	if !r.anchored {
		target = baseName
	}
	switch r.kind {
	case ruleKindAny:
		return true
	case ruleKindLiteral:
		return target == r.lit
	case ruleKindSuffix:
		return strings.HasSuffix(target, r.lit)
	case ruleKindPrefix:
		return strings.HasPrefix(target, r.lit)
	case ruleKindPrefixSuffix:
		return len(target) >= len(r.lit)+len(r.lit2) &&
			strings.HasPrefix(target, r.lit) &&
			strings.HasSuffix(target, r.lit2)
	case ruleKindSingleClass:
		minLen := len(r.lit) + len(r.lit2)
		if len(target) <= minLen || !strings.HasPrefix(target, r.lit) || !strings.HasSuffix(target, r.lit2) {
			return false
		}
		mid := target[len(r.lit) : len(target)-len(r.lit2)]
		if len(mid) == 1 {
			c := mid[0]
			if c < 0x80 {
				return (r.asciiMask[c>>6] & (uint64(1) << (c & 63))) != 0
			}
			return false
		}
		if !r.matchNonASCII {
			return false
		}
		_, size := utf8.DecodeRuneInString(mid)
		return size == len(mid)
	case ruleKindPathPrefix:
		return len(localRel) > len(r.lit) && strings.HasPrefix(localRel, r.lit)
	case ruleKindDoubleStarLiteral:
		if localRel == r.lit {
			return true
		}
		return len(localRel) > len(r.lit)+1 &&
			localRel[len(localRel)-len(r.lit)-1] == '/' &&
			strings.HasSuffix(localRel, r.lit)
	case ruleKindDoubleStarSuffix:
		return strings.HasSuffix(baseName, r.lit) &&
			(localRel == baseName || len(localRel) > len(baseName)+1)
	case ruleKindAnchoredStar:
		return len(localRel) >= len(r.lit)+len(r.lit2) &&
			strings.HasPrefix(localRel, r.lit) &&
			strings.HasSuffix(localRel, r.lit2) &&
			strings.IndexByte(localRel[len(r.lit):len(localRel)-len(r.lit2)], '/') < 0
	default:
		if r.lit != "" && !strings.HasPrefix(target, r.lit) {
			return false
		}
		if r.lit2 != "" && !strings.HasSuffix(target, r.lit2) {
			return false
		}
		return r.re.MatchString(target)
	}
}

func (r patternRule) canMatchDescendant(dirRel string) bool {
	if !r.anchored {
		return true
	}
	if len(r.segMatchers) > 0 && r.segMatchers[0].isDoubleStar {
		return true
	}
	rem := dirRel
	segIdx := 0
	for {
		if segIdx >= len(r.segMatchers) {
			return false
		}
		m := r.segMatchers[segIdx]
		if m.isDoubleStar {
			return true
		}
		var seg string
		slash := strings.IndexByte(rem, '/')
		if slash < 0 {
			seg = rem
		} else {
			seg = rem[:slash]
		}
		if m.hasLiteral {
			if seg != m.literal {
				return false
			}
		} else if !m.re.MatchString(seg) {
			return false
		}
		segIdx++
		if slash < 0 {
			break
		}
		rem = rem[slash+1:]
	}
	return len(r.segMatchers) > segIdx
}

func matchesAnyRule(rules []patternRule, relPath string, isDir bool) bool {
	if len(rules) == 0 {
		return false
	}
	baseName := fastBase(relPath)
	for i := range rules {
		if rules[i].matchesWithBase(relPath, baseName, isDir) {
			return true
		}
	}
	return false
}

func anyRuleCanMatchDescendant(rules []patternRule, dirRel string) bool {
	for i := range rules {
		if rules[i].canMatchDescendant(dirRel) {
			return true
		}
	}
	return false
}

func scanIndexedRules(list []indexedRule, bestIdx int, localRel, baseName string, isDir bool) int {
	for j := len(list) - 1; j >= 0; j-- {
		c := &list[j]
		if c.idx <= bestIdx {
			break
		}
		if c.rule.matchesWithBase(localRel, baseName, isDir) {
			return c.idx
		}
	}
	return bestIdx
}

func isGitignored(layers []gitignoreLayer, relPath string, isDir bool) bool {
	if len(layers) == 0 {
		return false
	}
	baseName := fastBase(relPath)
	baseBit := fastStrBit64(baseName)
	var baseFirstBit uint64
	if len(baseName) > 0 {
		baseFirstBit = uint64(1) << (baseName[0] & 63)
	}
	var ext string
	var extBit uint64
	if dot := strings.LastIndexByte(baseName, '.'); dot >= 0 && dot+1 < len(baseName) {
		ext = baseName[dot:]
		extBit = fastStrBit64(ext)
	}

	for li := len(layers) - 1; li >= 0; li-- {
		layer := &layers[li]

		bestIdx := -1
		litMask := layer.litAnyMask
		if isDir {
			litMask = layer.litDirMask
		}
		if (litMask & baseBit) != 0 {
			if p, ok := layer.litRules[baseName]; ok {
				if p.anyIdx > bestIdx {
					bestIdx = p.anyIdx
				}
				if isDir && p.dirIdx > bestIdx {
					bestIdx = p.dirIdx
				}
			}
		}
		if (layer.extMask & extBit) != 0 {
			if b, ok := layer.extRules[ext]; ok {
				if b.anyIdx > bestIdx {
					bestIdx = b.anyIdx
				}
				if isDir && b.dirIdx > bestIdx {
					bestIdx = b.dirIdx
				}
				if len(b.extra) > 0 {
					bestIdx = scanIndexedRules(b.extra, bestIdx, "", baseName, isDir)
				}
			}
		}
		if (layer.prefixAnyFirstMask & baseFirstBit) != 0 {
			for j := len(layer.prefixAnyRules) - 1; j >= 0; j-- {
				c := &layer.prefixAnyRules[j]
				if c.idx <= bestIdx {
					break
				}
				if strings.HasPrefix(baseName, c.rule.lit) {
					bestIdx = c.idx
					break
				}
			}
		}

		anchLitMask := layer.anchoredLitAnyMask
		if isDir {
			anchLitMask = layer.anchoredLitDirMask
		}
		if anchLitMask != 0 || layer.anchoredSegFirstMask != 0 || len(layer.otherAnyRules) > 0 || (isDir && len(layer.otherDirRules) > 0) {
			localRel := relPath
			if layer.basePrefix != "" && strings.HasPrefix(relPath, layer.basePrefix) {
				localRel = relPath[len(layer.basePrefix):]
			}
			if anchLitMask != 0 && (anchLitMask&fastStrBit64(localRel)) != 0 {
				if p, ok := layer.anchoredLitRules[localRel]; ok {
					if p.anyIdx > bestIdx {
						bestIdx = p.anyIdx
					}
					if isDir && p.dirIdx > bestIdx {
						bestIdx = p.dirIdx
					}
				}
			}
			if layer.anchoredSegFirstMask != 0 && len(localRel) > 0 {
				if (layer.anchoredSegFirstMask & (uint64(1) << (localRel[0] & 63))) != 0 {
					if bucket, ok := layer.anchoredByFirstSeg[fastFirstSeg(localRel)]; ok {
						bestIdx = scanIndexedRules(bucket, bestIdx, localRel, baseName, isDir)
					}
				}
			}
			if len(layer.otherAnyRules) > 0 {
				bestIdx = scanIndexedRules(layer.otherAnyRules, bestIdx, localRel, baseName, isDir)
			}
			if isDir && len(layer.otherDirRules) > 0 {
				bestIdx = scanIndexedRules(layer.otherDirRules, bestIdx, localRel, baseName, isDir)
			}
		}

		if bestIdx >= 0 {
			return !layer.rules[bestIdx].negated
		}
	}
	return false
}
