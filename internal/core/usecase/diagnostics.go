package usecase

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

const (
	maxDiagLogFileBytes  = 10 * 1024 * 1024
	maxDiagTotalLogBytes = 32 * 1024 * 1024
	maxAnonymizerEntries = 64
)

const (
	scanNone uint8 = iota
	scanNewline
	scanColon
	scanEqual
	scanAt
	scanB
	scanP
	scanS
	scanT
	scanK
	scanC
	scanY
	scanOne
	scanG
	scanA
	scanE
)

const (
	hintKVDelim uint8 = 1 << iota
	hintAt
	hintScheme
	hintAuth
	hintKVWord
	hintToken
)

var (
	kvSecretRe = regexp.MustCompile(
		`(?i)((?:\\?["'])?(?:password|passphrase|secret|token|client_secret|access_token|refresh_token|api_key|apikey|private_key|credential|restic_password|aws_secret_access_key|rclone_config_pass)(?:\\?["'])?\s*[:=]\s*)(\\"(?:\\.|[^"\\])*\\"|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,}"\\]+)`,
	)
	authHeaderRe = regexp.MustCompile(
		`(?i)\b(Authorization\s*:\s*(?:Bearer|Basic)\s+|Bearer\s+|Basic\s+)([A-Za-z0-9\-._~+/=]+)`,
	)
	sensitiveHeaderRe = regexp.MustCompile(
		`(?im)^((?:Cookie|Set-Cookie|X-API-Key|X-Auth-Token)\s*:\s*)(.+)$`,
	)
	urlCredsRe = regexp.MustCompile(
		`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s:@]+):([^/\s@]+)@`,
	)
	pemPrivateKeyRe = regexp.MustCompile(
		`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`,
	)
	knownTokensRe = regexp.MustCompile(
		`\b(?:ya29\.[A-Za-z0-9\-._~+/]+|1//[A-Za-z0-9\-._~+/]+|ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})\b`,
	)

	lineScanTable = [256]uint8{
		'\n': scanNewline,
		':':  scanColon,
		'=':  scanEqual,
		'@':  scanAt,
		'b':  scanB,
		'B':  scanB,
		'p':  scanP,
		'P':  scanP,
		's':  scanS,
		'S':  scanS,
		't':  scanT,
		'T':  scanT,
		'k':  scanK,
		'K':  scanK,
		'c':  scanC,
		'C':  scanC,
		'y':  scanY,
		'1':  scanOne,
		'g':  scanG,
		'A':  scanA,
		'e':  scanE,
	}

	cachedHostname      = sync.OnceValues(os.Hostname)
	anonymizerCache     sync.Map
	anonymizerCacheSize atomic.Int32
)

type anonymizerKey struct {
	homeDir  string
	hostname string
	username string
}

type anonymizerPlan struct {
	targets        []string
	replacements   []string
	replacer       *strings.Replacer
	safeSequential bool
}

// DiagnosticsUseCase generates redacted diagnostic ZIP bundles for troubleshooting.
type DiagnosticsUseCase struct {
	configStore port.ConfigStore
	history     port.HistoryStore
	envChecker  port.EnvChecker
	logsDir     string
	appVersion  string
}

// NewDiagnosticsUseCase creates a DiagnosticsUseCase.
func NewDiagnosticsUseCase(
	configStore port.ConfigStore,
	history port.HistoryStore,
	envChecker port.EnvChecker,
	logsDir string,
	appVersion string,
) *DiagnosticsUseCase {
	return &DiagnosticsUseCase{
		configStore: configStore,
		history:     history,
		envChecker:  envChecker,
		logsDir:     logsDir,
		appVersion:  appVersion,
	}
}

// ExportDiagnosticZIP creates a secret-redacted diagnostic ZIP bundle atomically with 0600 permissions.
func (u *DiagnosticsUseCase) ExportDiagnosticZIP(ctx context.Context, outPath string, anonymizePaths bool) error {
	cleanOut := filepath.Clean(strings.TrimSpace(outPath))
	if cleanOut == "" || cleanOut == "." {
		return domain.InvalidField("out_path", "output path is required")
	}
	if info, err := os.Lstat(cleanOut); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return domain.IOError(nil, "refusing to overwrite symbolic link")
	}

	cfg, err := u.configStore.Load(ctx)
	if err != nil {
		return err
	}

	outDir := filepath.Dir(cleanOut)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return domain.IOError(err, err.Error())
	}

	tmp, err := os.CreateTemp(outDir, ".kura-diag-*.zip.tmp")
	if err != nil {
		return domain.IOError(err, err.Error())
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return domain.IOError(err, err.Error())
	}

	zw := zip.NewWriter(tmp)

	homeDir, _ := os.UserHomeDir()
	username := ""
	if cur, err := user.Current(); err == nil {
		username = cur.Username
	}
	sanitize := func(text string) string {
		return RedactDiagnosticText(text, anonymizePaths, homeDir, username)
	}

	if u.envChecker != nil {
		health := u.envChecker.Check(ctx, cfg, u.appVersion)
		raw, _ := json.MarshalIndent(health, "", "  ")
		if err := writeZipEntry(zw, "env_health.json", sanitize(string(raw))); err != nil {
			_ = zw.Close()
			return err
		}
	}

	if rawCfg, err := os.ReadFile(u.configStore.ConfigPath()); err == nil {
		if err := writeZipEntry(zw, "config.toml", sanitize(string(rawCfg))); err != nil {
			_ = zw.Close()
			return err
		}
	} else {
		raw, _ := json.MarshalIndent(cfg, "", "  ")
		if err := writeZipEntry(zw, "config.json", sanitize(string(raw))); err != nil {
			_ = zw.Close()
			return err
		}
	}

	if u.history != nil {
		runs, err := u.history.QueryRuns(ctx, domain.RunFilter{Limit: 200})
		if err == nil {
			raw, _ := json.MarshalIndent(runs, "", "  ")
			if err := writeZipEntry(zw, "recent_runs.json", sanitize(string(raw))); err != nil {
				_ = zw.Close()
				return err
			}
		}
	}

	if u.logsDir != "" {
		if err := writeLogsToZip(zw, u.logsDir, sanitize); err != nil {
			_ = zw.Close()
			return err
		}
	}

	if err := zw.Close(); err != nil {
		return domain.IOError(err, err.Error())
	}
	if err := tmp.Sync(); err != nil {
		return domain.IOError(err, err.Error())
	}
	if err := tmp.Close(); err != nil {
		return domain.IOError(err, err.Error())
	}
	if err := os.Rename(tmpPath, cleanOut); err != nil {
		return domain.IOError(err, err.Error())
	}
	committed = true
	return nil
}

func writeLogsToZip(zw *zip.Writer, logsDir string, sanitize func(string) string) error {
	root, err := os.OpenRoot(logsDir)
	if err != nil {
		return nil //nolint:nilerr // missing logs directory is non-fatal for diagnostics
	}
	defer func() { _ = root.Close() }()

	dirFile, err := root.Open(".")
	if err != nil {
		return nil //nolint:nilerr // unreadable logs directory is non-fatal
	}
	entries, err := dirFile.ReadDir(-1)
	_ = dirFile.Close()
	if err != nil {
		return nil //nolint:nilerr // unreadable logs directory is non-fatal
	}

	var totalRead int64
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		info, lerr := root.Lstat(name)
		if lerr != nil || !info.Mode().IsRegular() {
			continue
		}
		remaining := maxDiagTotalLogBytes - totalRead
		if remaining <= 0 {
			break
		}
		limit := int64(maxDiagLogFileBytes)
		if remaining < limit {
			limit = remaining
		}
		f, ferr := root.Open(name)
		if ferr != nil {
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, limit))
		_ = f.Close()
		if rerr != nil {
			continue
		}
		totalRead += int64(len(raw))
		if err := writeZipEntry(zw, filepath.Join("logs", name), sanitize(string(raw))); err != nil {
			return err
		}
	}
	return nil
}

// RedactDiagnosticText unconditionally strips secrets and optionally anonymizes home paths, hostnames, and usernames.
func RedactDiagnosticText(text string, anonymizePaths bool, homeDir, username string) string {
	out := text
	if strings.Contains(out, "-----BEGIN ") && strings.Contains(out, "PRIVATE KEY-----") {
		out = pemPrivateKeyRe.ReplaceAllString(out, "[REDACTED PEM PRIVATE KEY]")
	}

	out = redactLines(out)

	if anonymizePaths {
		out = applyAnonymization(out, homeDir, username)
	}
	return out
}

func redactLines(text string) string {
	n := len(text)
	if n == 0 {
		return text
	}

	var b strings.Builder
	modified := false
	lineStart := 0
	var flags uint8

	flushLine := func(lineEnd int) {
		line := text[lineStart:lineEnd]
		headerHit := (line[0]|0x20 == 'c' || line[0]|0x20 == 's' || line[0]|0x20 == 'x') && hasSensitiveHeaderPrefix(line)
		needsRedact := headerHit ||
			flags&(hintAuth|hintToken) != 0 ||
			flags&(hintAt|hintScheme) == (hintAt|hintScheme) ||
			flags&(hintKVDelim|hintKVWord) == (hintKVDelim|hintKVWord)

		if needsRedact {
			redacted := applyLineRegexes(line, headerHit, flags)
			if redacted != line {
				if !modified {
					b.Grow(n)
					b.WriteString(text[:lineStart])
					modified = true
				}
				b.WriteString(redacted)
			} else if modified {
				b.WriteString(line)
			}
		} else if modified {
			b.WriteString(line)
		}
		lineStart = lineEnd
		flags = 0
	}

	for i := 0; i < n; i++ {
		m := lineScanTable[text[i]]
		if m == scanNone {
			continue
		}
		switch m {
		case scanNewline:
			flushLine(i + 1)
		case scanColon:
			flags |= hintKVDelim
			if i+2 < n && text[i+1] == '/' && text[i+2] == '/' {
				flags |= hintScheme
			}
		case scanEqual:
			flags |= hintKVDelim
		case scanAt:
			flags |= hintAt
		case scanB:
			if flags&hintAuth == 0 && i+5 <= n {
				c1 := text[i+1] | 0x20
				if c1 == 'a' && (text[i+2]|0x20) == 's' && (text[i+3]|0x20) == 'i' && (text[i+4]|0x20) == 'c' {
					flags |= hintAuth
				} else if c1 == 'e' && i+6 <= n && (text[i+2]|0x20) == 'a' && (text[i+3]|0x20) == 'r' && (text[i+4]|0x20) == 'e' && (text[i+5]|0x20) == 'r' {
					flags |= hintAuth
				}
			}
		case scanP:
			if flags&hintKVWord == 0 && i+4 <= n && (text[i+1]|0x20) == 'a' && (text[i+2]|0x20) == 's' && (text[i+3]|0x20) == 's' {
				flags |= hintKVWord
			}
		case scanS:
			if flags&hintKVWord == 0 && i+6 <= n && (text[i+1]|0x20) == 'e' && (text[i+2]|0x20) == 'c' && (text[i+3]|0x20) == 'r' && (text[i+4]|0x20) == 'e' && (text[i+5]|0x20) == 't' {
				flags |= hintKVWord
			}
		case scanT:
			if flags&hintKVWord == 0 && i+5 <= n && (text[i+1]|0x20) == 'o' && (text[i+2]|0x20) == 'k' && (text[i+3]|0x20) == 'e' && (text[i+4]|0x20) == 'n' {
				flags |= hintKVWord
			}
		case scanK:
			if flags&hintKVWord == 0 && i+3 <= n && (text[i+1]|0x20) == 'e' && (text[i+2]|0x20) == 'y' {
				flags |= hintKVWord
			}
		case scanC:
			if flags&hintKVWord == 0 && i+4 <= n && (text[i+1]|0x20) == 'r' && (text[i+2]|0x20) == 'e' && (text[i+3]|0x20) == 'd' {
				flags |= hintKVWord
			}
		case scanY:
			if flags&hintToken == 0 && i+5 <= n && text[i+1] == 'a' && text[i+2] == '2' && text[i+3] == '9' && text[i+4] == '.' {
				flags |= hintToken
			}
		case scanOne:
			if flags&hintToken == 0 && i+3 <= n && text[i+1] == '/' && text[i+2] == '/' {
				flags |= hintToken
			}
		case scanG:
			if flags&hintToken == 0 && i+4 <= n {
				if text[i+1] == 'h' && text[i+2] == 'p' && text[i+3] == '_' {
					flags |= hintToken
				} else if i+11 <= n && text[i:i+11] == "github_pat_" {
					flags |= hintToken
				}
			}
		case scanA:
			if flags&hintToken == 0 && i+4 <= n && text[i+1] == 'K' && text[i+2] == 'I' && text[i+3] == 'A' {
				flags |= hintToken
			}
		case scanE:
			if flags&hintToken == 0 && i+3 <= n && text[i+1] == 'y' && text[i+2] == 'J' {
				flags |= hintToken
			}
		}
	}
	if lineStart < n {
		flushLine(n)
	}
	if !modified {
		return text
	}
	return b.String()
}

func applyLineRegexes(line string, headerHit bool, hints uint8) string {
	out := line
	if hints&(hintAt|hintScheme) == (hintAt | hintScheme) {
		out = urlCredsRe.ReplaceAllString(out, "${1}[REDACTED]:[REDACTED]@")
	}
	if headerHit {
		out = sensitiveHeaderRe.ReplaceAllString(out, "${1}[REDACTED]")
	}
	if hints&hintAuth != 0 {
		out = authHeaderRe.ReplaceAllString(out, "${1}[REDACTED]")
	}
	if hints&(hintKVDelim|hintKVWord) == (hintKVDelim | hintKVWord) {
		out = kvSecretRe.ReplaceAllStringFunc(out, redactKVMatch)
	}
	if hints&hintToken != 0 {
		out = knownTokensRe.ReplaceAllString(out, "[REDACTED]")
	}
	return out
}

func redactKVMatch(match string) string {
	idx := strings.IndexAny(match, ":=")
	if idx < 0 {
		return "[REDACTED]"
	}
	if strings.Contains(match[:idx], `\"`) {
		return match[:idx+1] + `\"[REDACTED]\"`
	}
	return match[:idx+1] + ` "[REDACTED]"`
}

func hasSensitiveHeaderPrefix(line string) bool {
	if len(line) < 7 {
		return false
	}
	var rest string
	switch line[0] | 0x20 {
	case 'c':
		if !hasFoldPrefixASCII(line, "cookie") {
			return false
		}
		rest = line[len("cookie"):]
	case 's':
		if !hasFoldPrefixASCII(line, "set-cookie") {
			return false
		}
		rest = line[len("set-cookie"):]
	case 'x':
		switch {
		case hasFoldPrefixASCII(line, "x-api-key"):
			rest = line[len("x-api-key"):]
		case hasFoldPrefixASCII(line, "x-auth-token"):
			rest = line[len("x-auth-token"):]
		default:
			return false
		}
	default:
		return false
	}
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case ':':
			return true
		case ' ', '\t':
			continue
		default:
			return false
		}
	}
	return false
}

func hasFoldPrefixASCII(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b |= 0x20
		}
		if b != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func applyAnonymization(out, homeDir, username string) string {
	hostname := ""
	if h, err := cachedHostname(); err == nil && len(h) >= 3 {
		hostname = h
	}
	if len(username) < 3 {
		username = ""
	}
	if homeDir == "" && hostname == "" && username == "" {
		return out
	}

	if runtime.GOOS == "windows" {
		if homeDir != "" {
			for _, v := range homeDirVariants(homeDir) {
				out = replacePathVariant(out, v, "<HOME>")
			}
		}
		if hostname == "" && username == "" {
			return out
		}
		plan := loadAnonymizerPlan(anonymizerKey{hostname: hostname, username: username})
		return executeAnonymizerPlan(out, plan)
	}

	plan := loadAnonymizerPlan(anonymizerKey{
		homeDir:  homeDir,
		hostname: hostname,
		username: username,
	})
	return executeAnonymizerPlan(out, plan)
}

func loadAnonymizerPlan(key anonymizerKey) *anonymizerPlan {
	if cached, ok := anonymizerCache.Load(key); ok {
		if plan, ok := cached.(*anonymizerPlan); ok {
			return plan
		}
	}
	plan := buildAnonymizerPlan(key)
	if anonymizerCacheSize.Load() < maxAnonymizerEntries {
		if _, loaded := anonymizerCache.LoadOrStore(key, plan); !loaded {
			anonymizerCacheSize.Add(1)
		}
	}
	return plan
}

func buildAnonymizerPlan(key anonymizerKey) *anonymizerPlan {
	var targets []string
	var replacements []string
	var pairs []string
	if key.homeDir != "" {
		for _, v := range homeDirVariants(key.homeDir) {
			targets = append(targets, v)
			replacements = append(replacements, "<HOME>")
			pairs = append(pairs, v, "<HOME>")
		}
	}
	if key.hostname != "" {
		targets = append(targets, key.hostname)
		replacements = append(replacements, "<HOST>")
		pairs = append(pairs, key.hostname, "<HOST>")
	}
	if key.username != "" {
		targets = append(targets, key.username)
		replacements = append(replacements, "<USER>")
		pairs = append(pairs, key.username, "<USER>")
	}
	safeSeq := true
	for i := 0; i < len(replacements); i++ {
		for j := i + 1; j < len(targets); j++ {
			if strings.Contains(replacements[i], targets[j]) {
				safeSeq = false
				break
			}
		}
		if !safeSeq {
			break
		}
	}
	var replacer *strings.Replacer
	if len(pairs) > 0 {
		replacer = strings.NewReplacer(pairs...)
	}
	return &anonymizerPlan{
		targets:        targets,
		replacements:   replacements,
		replacer:       replacer,
		safeSequential: safeSeq,
	}
}

func executeAnonymizerPlan(out string, plan *anonymizerPlan) string {
	if plan == nil || len(plan.targets) == 0 {
		return out
	}
	if plan.safeSequential {
		for i, target := range plan.targets {
			if strings.Contains(out, target) {
				out = strings.ReplaceAll(out, target, plan.replacements[i])
			}
		}
		return out
	}
	anyFound := false
	for _, target := range plan.targets {
		if strings.Contains(out, target) {
			anyFound = true
			break
		}
	}
	if !anyFound || plan.replacer == nil {
		return out
	}
	return plan.replacer.Replace(out)
}

func homeDirVariants(homeDir string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	add(strings.ReplaceAll(homeDir, `\`, `\\`))
	add(homeDir)
	add(filepath.ToSlash(homeDir))
	return out
}

func replacePathVariant(text, target, replacement string) string {
	if runtime.GOOS == "windows" {
		re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(target))
		if err == nil {
			return re.ReplaceAllString(text, replacement)
		}
	}
	return strings.ReplaceAll(text, target, replacement)
}

func writeZipEntry(zw *zip.Writer, name, content string) error {
	w, err := zw.Create(filepath.ToSlash(name))
	if err != nil {
		return domain.IOError(err, fmt.Sprintf("zip create %s: %v", name, err))
	}
	if _, err := w.Write([]byte(content)); err != nil {
		return domain.IOError(err, fmt.Sprintf("zip write %s: %v", name, err))
	}
	return nil
}
