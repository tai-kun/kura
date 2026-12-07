package domain

import (
	"regexp"
	"strings"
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
		`(?i)((?:\\?["'])?(?:password|passphrase|secret|token|client_secret|access_token|refresh_token|api_key|apikey|private_key|credential|restic_password|aws_secret_access_key|rclone_config_pass)(?:\\?["'])?\s*[:=]\s*)(\{[^}\r\n]*\}|\\"(?:\\.|[^"\\])*\\"|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,}"&\\]+)`,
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
)

// RedactSecrets masks credentials, OAuth tokens, private keys, and secret key-value fields in s.
func RedactSecrets(s string) string {
	out := s
	if strings.Contains(out, "-----BEGIN ") && strings.Contains(out, "PRIVATE KEY-----") {
		out = pemPrivateKeyRe.ReplaceAllString(out, "[REDACTED PEM PRIVATE KEY]")
	}
	return redactSecretLines(out)
}

// RedactErrorParams returns a shallow-copied parameter map with all string values redacted via RedactSecrets.
func RedactErrorParams(params map[string]any) map[string]any {
	if len(params) == 0 {
		return nil
	}
	out := make(map[string]any, len(params))
	for k, v := range params {
		out[k] = redactAnyValue(v)
	}
	return out
}

func redactAnyValue(v any) any {
	switch tv := v.(type) {
	case string:
		return RedactSecrets(tv)
	case []string:
		cp := make([]string, len(tv))
		for i, item := range tv {
			cp[i] = RedactSecrets(item)
		}
		return cp
	case map[string]any:
		return RedactErrorParams(tv)
	default:
		return v
	}
}

func redactSecretLines(text string) string {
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
