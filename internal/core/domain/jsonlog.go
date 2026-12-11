package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	LogLevelDebug = "debug"
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"

	LogSourceKura   = "kura"
	LogSourceRestic = "restic"
	LogSourceRclone = "rclone"
	LogSourceLegacy = "legacy"

	maxJSONLogMessageBytes = 16 * 1024
	maxJSONLogItemBytes    = 4 * 1024
	maxJSONLogLineBytes    = 32 * 1024
	truncationMarkerSlack  = 256
)

// JSONLogEntry represents a single structured log record in the unified JSONL schema.
type JSONLogEntry struct {
	Time      string         `json:"time"`
	Level     string         `json:"level"`
	Source    string         `json:"source"`
	Msg       string         `json:"msg"`
	Event     string         `json:"event,omitempty"`
	Stream    string         `json:"stream,omitempty"`
	ErrorCode string         `json:"error_code,omitempty"`
	Item      string         `json:"item,omitempty"`
	Attrs     map[string]any `json:"attrs,omitempty"`
}

// NormalizeLogLevel maps arbitrary log level names into one of debug, info, warn, or error.
func NormalizeLogLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug", "trace":
		return LogLevelDebug
	case "warn", "warning":
		return LogLevelWarn
	case "error", "err", "critical", "crit", "fatal", "panic", "alert", "emerg", "emergency":
		return LogLevelError
	case "info", "notice", "":
		return LogLevelInfo
	default:
		return LogLevelInfo
	}
}

// NormalizeLogSource normalizes a log source identifier into kura, restic, rclone, or legacy.
func NormalizeLogSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case LogSourceKura:
		return LogSourceKura
	case LogSourceRestic:
		return LogSourceRestic
	case LogSourceRclone:
		return LogSourceRclone
	case LogSourceLegacy:
		return LogSourceLegacy
	default:
		return LogSourceKura
	}
}

func isUnifiedLogSource(raw string) bool {
	switch raw {
	case LogSourceKura, LogSourceRestic, LogSourceRclone, LogSourceLegacy:
		return true
	default:
		return false
	}
}

func isUnifiedLogLevel(raw string) bool {
	switch raw {
	case LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError:
		return true
	default:
		return false
	}
}

func isSensitiveKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "password",
		"passphrase",
		"secret",
		"token",
		"client_secret",
		"client-secret",
		"access_token",
		"access-token",
		"refresh_token",
		"refresh-token",
		"id_token",
		"id-token",
		"api_key",
		"api-key",
		"apikey",
		"private_key",
		"private-key",
		"credential",
		"credentials",
		"authorization",
		"cookie",
		"set-cookie",
		"x-api-key",
		"x-auth-token",
		"restic_password",
		"aws_secret_access_key",
		"rclone_config_pass":
		return true
	default:
		return false
	}
}

// FormatJSONLogEntry normalizes, redacts, and serializes entry as a single valid JSONL line.
func FormatJSONLogEntry(entry JSONLogEntry) string {
	return formatJSONLogEntryWithTransform(entry, time.Now().UTC(), RedactSecrets)
}

func formatJSONLogEntryWithTransform(entry JSONLogEntry, fallbackTime time.Time, transform func(string) string) string {
	if transform == nil {
		transform = RedactSecrets
	}
	entry.Time = normalizeLogTime(entry.Time, fallbackTime)
	entry.Level = NormalizeLogLevel(entry.Level)
	entry.Source = NormalizeLogSource(entry.Source)
	entry.Msg = truncateUTF8(transform(strings.ToValidUTF8(entry.Msg, "\uFFFD")), maxJSONLogMessageBytes)
	if entry.Event != "" {
		entry.Event = transform(strings.ToValidUTF8(entry.Event, "\uFFFD"))
	}
	if entry.Stream != "" {
		entry.Stream = transform(strings.ToValidUTF8(entry.Stream, "\uFFFD"))
	}
	if entry.ErrorCode != "" {
		entry.ErrorCode = transform(strings.ToValidUTF8(entry.ErrorCode, "\uFFFD"))
	}
	if entry.Item != "" {
		entry.Item = truncateUTF8(transform(strings.ToValidUTF8(entry.Item, "\uFFFD")), maxJSONLogItemBytes)
	}
	if len(entry.Attrs) > 0 {
		if m, ok := TransformJSONValue(entry.Attrs, transform).(map[string]any); ok {
			entry.Attrs = m
		} else {
			entry.Attrs = nil
		}
	}

	line, err := marshalCompactJSON(entry)
	if err != nil || len(line) > maxJSONLogLineBytes {
		entry.Attrs = nil
		line, err = marshalCompactJSON(entry)
		if err == nil && len(line) > maxJSONLogLineBytes {
			line, err = shrinkOversizedJSONLogEntry(entry)
		}
		if err != nil {
			fallback := JSONLogEntry{
				Time:   entry.Time,
				Level:  entry.Level,
				Source: entry.Source,
				Event:  "raw_line",
				Msg:    "failed to serialize log entry",
			}
			line, _ = marshalCompactJSON(fallback)
		}
	}
	return line
}

func shrinkOversizedJSONLogEntry(entry JSONLogEntry) (string, error) {
	if len(entry.Item) > 512 {
		entry.Item = truncateUTF8(entry.Item, 512)
	}
	msgLimit := len(entry.Msg)
	for {
		line, err := marshalCompactJSON(entry)
		if err != nil || len(line) <= maxJSONLogLineBytes || msgLimit <= 64 {
			return line, err
		}
		msgLimit /= 2
		entry.Msg = truncateUTF8(entry.Msg, msgLimit)
	}
}

func normalizeLogTime(raw string, fallback time.Time) string {
	if fallback.IsZero() {
		fallback = time.Now().UTC()
	} else {
		fallback = fallback.UTC()
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback.Format(time.RFC3339Nano)
	}
	if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return parsed.UTC().Format(time.RFC3339Nano)
	}
	if parsed, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return parsed.UTC().Format(time.RFC3339Nano)
	}
	return fallback.Format(time.RFC3339Nano)
}

func marshalCompactJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return string(b), nil
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const ellipsis = "..."
	if maxBytes <= len(ellipsis) {
		return truncateUTF8Raw(s, maxBytes)
	}
	return truncateUTF8Raw(s, maxBytes-len(ellipsis)) + ellipsis
}

func truncateUTF8Raw(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut > 0 && !utf8.ValidString(s[:cut]) {
		r, size := utf8.DecodeLastRuneInString(s[:cut])
		if r == utf8.RuneError && size == 1 {
			cut--
		}
	}
	return s[:cut]
}

// JSONLogBuffer buffers unified JSONL lines with a head-tail byte budget without splitting lines.
type JSONLogBuffer struct {
	headLimit    int
	tailLimit    int
	head         []string
	headBytes    int
	tail         []string
	tailBytes    int
	omittedLines int
	omittedBytes int
	headFull     bool
}

// NewJSONLogBuffer creates a line-oriented head-tail JSONL buffer.
func NewJSONLogBuffer(headLimit, tailLimit int) *JSONLogBuffer {
	if headLimit < 0 {
		headLimit = 0
	}
	if tailLimit < 0 {
		tailLimit = 0
	}
	return &JSONLogBuffer{
		headLimit: headLimit,
		tailLimit: tailLimit,
	}
}

// WriteEntry formats entry into unified JSONL and appends it to the buffer.
func (b *JSONLogBuffer) WriteEntry(entry JSONLogEntry) {
	b.WriteLine(FormatJSONLogEntry(entry))
}

// WriteLine appends a single JSONL line to the buffer, wrapping non-JSON lines as raw_line entries.
func (b *JSONLogBuffer) WriteLine(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}
	if !isJSONObjectLine(trimmed) || !utf8.ValidString(trimmed) {
		trimmed = FormatJSONLogEntry(JSONLogEntry{
			Level:  LogLevelInfo,
			Source: LogSourceKura,
			Event:  "raw_line",
			Msg:    strings.ToValidUTF8(trimmed, "\uFFFD"),
		})
	}

	if !b.headFull {
		needed := len(trimmed)
		if len(b.head) > 0 {
			needed++
		}
		if b.headBytes+needed <= b.headLimit {
			b.head = append(b.head, trimmed)
			b.headBytes += needed
			return
		}
		b.headFull = true
	}

	if b.tailLimit <= 0 || len(trimmed) > b.tailLimit {
		b.omittedLines++
		b.omittedBytes += len(trimmed)
		return
	}

	if len(b.tail) > 0 {
		b.tailBytes++
	}
	b.tail = append(b.tail, trimmed)
	b.tailBytes += len(trimmed)

	for len(b.tail) > 0 && b.tailBytes > b.tailLimit {
		dropped := b.tail[0]
		b.tail[0] = ""
		b.tail = b.tail[1:]
		b.omittedLines++
		b.omittedBytes += len(dropped)
		b.tailBytes -= len(dropped)
		if len(b.tail) > 0 {
			b.tailBytes--
		} else {
			b.tail = b.tail[:0]
		}
	}
}

// Len returns the approximate buffered byte length excluding any truncation marker.
func (b *JSONLogBuffer) Len() int {
	total := b.headBytes + b.tailBytes
	if len(b.head) > 0 && len(b.tail) > 0 {
		total++
	}
	return total
}

// String renders the buffered lines as a valid JSONL string within headLimit+tailLimit bytes,
// inserting a log_truncated entry if lines were omitted.
func (b *JSONLogBuffer) String() string {
	totalLines := len(b.head) + len(b.tail)
	if totalLines == 0 && b.omittedLines == 0 {
		return ""
	}
	maxTotal := b.headLimit + b.tailLimit
	if b.omittedLines == 0 {
		lines := make([]string, 0, totalLines)
		lines = append(lines, b.head...)
		lines = append(lines, b.tail...)
		out := strings.Join(lines, "\n")
		if maxTotal <= 0 || len(out) <= maxTotal {
			return out
		}
	}

	headEnd := len(b.head)
	tailStart := 0
	omittedLines := b.omittedLines
	omittedBytes := b.omittedBytes
	now := time.Now().UTC()

	for {
		if omittedLines == 0 {
			if tailStart < len(b.tail) {
				omittedLines++
				omittedBytes += len(b.tail[tailStart])
				tailStart++
				continue
			}
			if headEnd > 0 {
				headEnd--
				omittedLines++
				omittedBytes += len(b.head[headEnd])
				continue
			}
			return ""
		}

		marker := formatLogTruncatedEntry(omittedLines, omittedBytes, now)
		lines := make([]string, 0, headEnd+(len(b.tail)-tailStart)+1)
		lines = append(lines, b.head[:headEnd]...)
		lines = append(lines, marker)
		lines = append(lines, b.tail[tailStart:]...)
		out := strings.Join(lines, "\n")
		if maxTotal <= 0 || len(out) <= maxTotal {
			return out
		}
		if tailStart < len(b.tail) {
			omittedLines++
			omittedBytes += len(b.tail[tailStart])
			tailStart++
			continue
		}
		if headEnd > 0 {
			headEnd--
			omittedLines++
			omittedBytes += len(b.head[headEnd])
			continue
		}
		allLines := make([]string, 0, totalLines)
		allLines = append(allLines, b.head...)
		allLines = append(allLines, b.tail...)
		return fitValidLinesWithinBudget(allLines, maxTotal)
	}
}

func formatLogTruncatedEntry(omittedLines, omittedBytes int, ts time.Time) string {
	return formatJSONLogEntryWithTransform(JSONLogEntry{
		Time:   ts.UTC().Format(time.RFC3339Nano),
		Level:  LogLevelWarn,
		Source: LogSourceKura,
		Event:  "log_truncated",
		Msg:    fmt.Sprintf("omitted %d log lines (%d bytes)", omittedLines, omittedBytes),
		Attrs: map[string]any{
			"omitted_lines": omittedLines,
			"omitted_bytes": omittedBytes,
		},
	}, ts, RedactSecrets)
}

// TruncateJSONL performs line-oriented head-tail truncation so the output is always <= maxBytes,
// valid UTF-8, and every non-empty line is valid JSON.
func TruncateJSONL(jsonl string, maxBytes int) string {
	if maxBytes <= 0 || strings.TrimSpace(jsonl) == "" {
		return ""
	}

	now := time.Now().UTC()
	rawLines := strings.Split(jsonl, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, raw := range rawLines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if !isJSONObjectLine(trimmed) || !utf8.ValidString(trimmed) {
			trimmed = formatJSONLogEntryWithTransform(JSONLogEntry{
				Time:   now.Format(time.RFC3339Nano),
				Level:  LogLevelInfo,
				Source: LogSourceLegacy,
				Event:  "raw_line",
				Msg:    strings.ToValidUTF8(trimmed, "\uFFFD"),
			}, now, RedactSecrets)
		}
		lines = append(lines, trimmed)
	}
	if len(lines) == 0 {
		return ""
	}

	joined := strings.Join(lines, "\n")
	if len(joined) <= maxBytes {
		return joined
	}

	headBudget := 0
	if maxBytes > truncationMarkerSlack {
		headBudget = (maxBytes - truncationMarkerSlack) / 4
	}

	headEnd := 0
	headBytes := 0
	for headEnd < len(lines) {
		needed := len(lines[headEnd])
		if headEnd > 0 {
			needed++
		}
		if headBytes+needed > headBudget {
			break
		}
		headBytes += needed
		headEnd++
	}

	tailBudget := maxBytes - headBytes - truncationMarkerSlack
	if headEnd > 0 {
		tailBudget--
	}
	if tailBudget < 0 {
		tailBudget = 0
	}

	tailStart := len(lines)
	tailBytes := 0
	for tailStart > headEnd {
		cand := lines[tailStart-1]
		needed := len(cand)
		if tailStart < len(lines) {
			needed++
		}
		if tailBytes+needed > tailBudget {
			break
		}
		tailBytes += needed
		tailStart--
	}

	for {
		omittedLines := tailStart - headEnd
		omittedBytes := 0
		for i := headEnd; i < tailStart; i++ {
			omittedBytes += len(lines[i])
		}

		if omittedLines == 0 {
			out := strings.Join(lines, "\n")
			if len(out) <= maxBytes {
				return out
			}
			if tailStart < len(lines) {
				tailStart++
				continue
			}
			if headEnd > 0 {
				headEnd--
				continue
			}
			return ""
		}

		marker := formatLogTruncatedEntry(omittedLines, omittedBytes, now)
		parts := make([]string, 0, headEnd+(len(lines)-tailStart)+1)
		parts = append(parts, lines[:headEnd]...)
		parts = append(parts, marker)
		parts = append(parts, lines[tailStart:]...)
		out := strings.Join(parts, "\n")
		if len(out) <= maxBytes {
			return out
		}

		if tailStart < len(lines) {
			tailStart++
			continue
		}
		if headEnd > 0 {
			headEnd--
			continue
		}

		return fitValidLinesWithinBudget(lines, maxBytes)
	}
}

func fitValidLinesWithinBudget(lines []string, maxBytes int) string {
	var fit []string
	used := 0
	for _, l := range lines {
		needed := len(l)
		if len(fit) > 0 {
			needed++
		}
		if used+needed <= maxBytes {
			fit = append(fit, l)
			used += needed
		}
	}
	return strings.Join(fit, "\n")
}

// NormalizeJSONL converts arbitrary mixed log lines (unified JSONL, rclone JSON, restic JSON, or plain text)
// into redacted unified JSONL lines.
func NormalizeJSONL(raw, defaultSource, defaultLevel string, fallbackTime time.Time) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	if fallbackTime.IsZero() {
		fallbackTime = time.Now().UTC()
	} else {
		fallbackTime = fallbackTime.UTC()
	}

	rawLines := strings.Split(raw, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		out = append(out, NormalizeJSONLLine(trimmed, defaultSource, defaultLevel, "", "", fallbackTime))
	}
	return strings.Join(out, "\n")
}

// NormalizeJSONLLine normalizes a single log line into the unified JSONL schema with optional stream and default event.
func NormalizeJSONLLine(line, defaultSource, defaultLevel, stream, defaultEvent string, fallbackTime time.Time) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	if fallbackTime.IsZero() {
		fallbackTime = time.Now().UTC()
	} else {
		fallbackTime = fallbackTime.UTC()
	}

	normSource := NormalizeLogSource(defaultSource)
	normLevel := NormalizeLogLevel(defaultLevel)

	obj, ok := decodeJSONObject(trimmed)
	if !ok {
		event := defaultEvent
		if event == "" {
			event = "raw_line"
		}
		return formatJSONLogEntryWithTransform(JSONLogEntry{
			Time:   fallbackTime.Format(time.RFC3339Nano),
			Level:  normLevel,
			Source: normSource,
			Event:  event,
			Stream: stream,
			Msg:    trimmed,
		}, fallbackTime, RedactSecrets)
	}

	if isAlreadyUnified(obj) {
		return normalizeUnifiedObject(obj, stream, fallbackTime)
	}
	if msgType, hasRestic := stringField(obj, "message_type"); hasRestic && msgType != "" {
		return normalizeResticObject(obj, msgType, normLevel, stream, fallbackTime)
	}
	if isRcloneObject(obj, normSource) {
		return normalizeRcloneObject(obj, normLevel, stream, defaultEvent, fallbackTime)
	}
	return normalizeGenericObject(obj, normSource, normLevel, stream, defaultEvent, fallbackTime)
}

func isAlreadyUnified(obj map[string]any) bool {
	src, hasSrc := stringField(obj, "source")
	if !hasSrc || !isUnifiedLogSource(strings.ToLower(strings.TrimSpace(src))) {
		return false
	}
	_, hasTime := stringField(obj, "time")
	_, hasLevel := stringField(obj, "level")
	_, hasMsg := stringField(obj, "msg")
	return hasTime && hasLevel && hasMsg
}

func normalizeUnifiedObject(obj map[string]any, stream string, fallbackTime time.Time) string {
	redacted, ok := TransformJSONValue(obj, RedactSecrets).(map[string]any)
	if !ok {
		redacted = map[string]any{}
	}
	timeVal, _ := stringField(redacted, "time")
	levelVal, _ := stringField(redacted, "level")
	srcVal, _ := stringField(redacted, "source")
	msgVal, _ := stringField(redacted, "msg")

	redacted["time"] = normalizeLogTime(timeVal, fallbackTime)
	redacted["level"] = NormalizeLogLevel(levelVal)
	redacted["source"] = NormalizeLogSource(srcVal)
	redacted["msg"] = truncateUTF8(strings.ToValidUTF8(msgVal, "\uFFFD"), maxJSONLogMessageBytes)
	if stream != "" {
		if existing, _ := stringField(redacted, "stream"); existing == "" {
			redacted["stream"] = stream
		}
	}

	line, err := marshalCompactJSON(redacted)
	if err != nil {
		return formatJSONLogEntryWithTransform(JSONLogEntry{
			Time:   timeVal,
			Level:  levelVal,
			Source: srcVal,
			Stream: stream,
			Msg:    msgVal,
		}, fallbackTime, RedactSecrets)
	}
	return line
}

func normalizeResticObject(obj map[string]any, msgType, defaultLevel, stream string, fallbackTime time.Time) string {
	ts, _ := stringField(obj, "time")
	item, _ := stringField(obj, "item")
	level := defaultLevel
	event := msgType
	msg := ""

	switch msgType {
	case "error":
		level = LogLevelError
		event = "file_error"
		if errObj, ok := obj["error"].(map[string]any); ok {
			msg, _ = stringField(errObj, "message")
		} else if errStr, ok := obj["error"].(string); ok {
			msg = errStr
		}
		if msg == "" {
			msg, _ = stringField(obj, "message")
		}
		if msg == "" {
			msg = item
		}
	case "exit_error":
		level = LogLevelError
		event = "exit_error"
		msg, _ = stringField(obj, "message")
	default:
		msg, _ = stringField(obj, "message")
		if msg == "" {
			msg, _ = stringField(obj, "msg")
		}
		if msg == "" {
			msg = msgType
		}
	}

	attrs := make(map[string]any)
	for k, v := range obj {
		switch k {
		case "message_type", "time", "item", "message", "msg", "error":
			continue
		default:
			attrs[k] = v
		}
	}
	if len(attrs) == 0 {
		attrs = nil
	}

	return formatJSONLogEntryWithTransform(JSONLogEntry{
		Time:   ts,
		Level:  level,
		Source: LogSourceRestic,
		Event:  event,
		Stream: stream,
		Item:   item,
		Msg:    msg,
		Attrs:  attrs,
	}, fallbackTime, RedactSecrets)
}

func isRcloneObject(obj map[string]any, defaultSource string) bool {
	if defaultSource == LogSourceRclone {
		return true
	}
	if src, hasSrc := stringField(obj, "source"); hasSrc && strings.Contains(src, ".go:") {
		return true
	}
	if statsMap, ok := obj["stats"].(map[string]any); ok {
		if _, hasBytes := statsMap["bytes"]; hasBytes {
			return true
		}
		if _, hasTransfers := statsMap["transfers"]; hasTransfers {
			return true
		}
		if _, hasChecks := statsMap["checks"]; hasChecks {
			return true
		}
	}
	return false
}

func normalizeRcloneObject(obj map[string]any, defaultLevel, stream, defaultEvent string, fallbackTime time.Time) string {
	ts, _ := stringField(obj, "time")
	lvl, hasLvl := stringField(obj, "level")
	if !hasLvl || lvl == "" {
		lvl = defaultLevel
	}
	msg, _ := stringField(obj, "msg")
	item, _ := stringField(obj, "object")

	event := defaultEvent
	if _, hasStats := obj["stats"]; hasStats {
		event = "stats"
	} else if event == "" {
		event = "sync"
	}

	attrs := make(map[string]any)
	for k, v := range obj {
		switch k {
		case "time", "level", "msg", "object", "source":
			continue
		default:
			attrs[k] = v
		}
	}
	if len(attrs) == 0 {
		attrs = nil
	}

	return formatJSONLogEntryWithTransform(JSONLogEntry{
		Time:   ts,
		Level:  lvl,
		Source: LogSourceRclone,
		Event:  event,
		Stream: stream,
		Item:   item,
		Msg:    msg,
		Attrs:  attrs,
	}, fallbackTime, RedactSecrets)
}

func normalizeGenericObject(obj map[string]any, defaultSource, defaultLevel, stream, defaultEvent string, fallbackTime time.Time) string {
	ts, _ := stringField(obj, "time")
	lvl, hasLvl := stringField(obj, "level")
	if !hasLvl || lvl == "" {
		lvl = defaultLevel
	}
	msg, _ := stringField(obj, "msg")
	if msg == "" {
		msg, _ = stringField(obj, "message")
	}
	event, _ := stringField(obj, "event")
	if event == "" {
		event = defaultEvent
	}
	errCode, _ := stringField(obj, "error_code")
	item, _ := stringField(obj, "item")
	if item == "" {
		item, _ = stringField(obj, "object")
	}
	st, _ := stringField(obj, "stream")
	if st == "" {
		st = stream
	}

	attrs := make(map[string]any)
	for k, v := range obj {
		switch k {
		case "time", "level", "source", "msg", "message", "event", "stream", "error_code", "item", "object":
			continue
		default:
			attrs[k] = v
		}
	}
	if msg == "" {
		rawLine, _ := marshalCompactJSON(obj)
		msg = rawLine
		if event == "" {
			event = "raw_line"
		}
	}
	if len(attrs) == 0 {
		attrs = nil
	}

	return formatJSONLogEntryWithTransform(JSONLogEntry{
		Time:      ts,
		Level:     lvl,
		Source:    defaultSource,
		Event:     event,
		Stream:    st,
		ErrorCode: errCode,
		Item:      item,
		Msg:       msg,
		Attrs:     attrs,
	}, fallbackTime, RedactSecrets)
}

// RedactJSONL parses each JSONL line, recursively applies transform to every string value,
// and re-marshals it so redaction never breaks JSON syntax.
func RedactJSONL(raw string, transform func(string) string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	if transform == nil {
		transform = RedactSecrets
	}
	now := time.Now().UTC()
	rawLines := strings.Split(raw, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		obj, ok := decodeJSONObject(trimmed)
		if !ok {
			out = append(out, formatJSONLogEntryWithTransform(JSONLogEntry{
				Time:   now.Format(time.RFC3339Nano),
				Level:  LogLevelInfo,
				Source: LogSourceLegacy,
				Event:  "raw_line",
				Msg:    trimmed,
			}, now, transform))
			continue
		}
		redacted := TransformJSONValue(obj, transform)
		encoded, err := marshalCompactJSON(redacted)
		if err != nil {
			out = append(out, formatJSONLogEntryWithTransform(JSONLogEntry{
				Time:   now.Format(time.RFC3339Nano),
				Level:  LogLevelInfo,
				Source: LogSourceLegacy,
				Event:  "raw_line",
				Msg:    trimmed,
			}, now, transform))
			continue
		}
		out = append(out, encoded)
	}
	return strings.Join(out, "\n")
}

// IsValidJSONL reports whether every non-empty line in raw is a valid JSON object.
func IsValidJSONL(raw string) bool {
	if raw == "" {
		return true
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !isJSONObjectLine(trimmed) {
			return false
		}
	}
	return true
}

// IsUnifiedJSONL reports whether every non-empty line in raw is a JSON object conforming to
// the unified log schema (non-empty time, lowercase level, unified source, and msg string).
func IsUnifiedJSONL(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return true
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		obj, ok := decodeJSONObject(trimmed)
		if !ok {
			return false
		}
		ts, hasTime := stringField(obj, "time")
		lvl, hasLevel := stringField(obj, "level")
		src, hasSrc := stringField(obj, "source")
		_, hasMsg := stringField(obj, "msg")
		if !hasTime || strings.TrimSpace(ts) == "" || !hasLevel || !isUnifiedLogLevel(lvl) || !hasSrc || !isUnifiedLogSource(src) || !hasMsg {
			return false
		}
	}
	return true
}

// DetailLogContainsMessage reports whether any warn or error JSONL entry in detailLog
// already contains targetMsg in its decoded msg field.
func DetailLogContainsMessage(detailLog, targetMsg string) bool {
	target := strings.TrimSpace(targetMsg)
	if target == "" || strings.TrimSpace(detailLog) == "" {
		return false
	}
	for _, line := range strings.Split(detailLog, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		obj, ok := decodeJSONObject(trimmed)
		if !ok {
			continue
		}
		lvl, _ := stringField(obj, "level")
		normLvl := NormalizeLogLevel(lvl)
		if normLvl != LogLevelError && normLvl != LogLevelWarn {
			continue
		}
		msg, ok := stringField(obj, "msg")
		if !ok || msg == "" {
			continue
		}
		if msg == target || strings.Contains(msg, target) {
			return true
		}
	}
	return false
}

func isJSONObjectLine(trimmed string) bool {
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' && json.Valid([]byte(trimmed))
}

func decodeJSONObject(trimmed string) (map[string]any, bool) {
	if !isJSONObjectLine(trimmed) {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, false
	}
	return obj, true
}

// TransformJSONValue recursively transforms strings, map keys, and nested JSON structures
// while redacting values under sensitive key names to "[REDACTED]".
func TransformJSONValue(v any, transform func(string) string) any {
	if transform == nil {
		transform = RedactSecrets
	}
	switch tv := v.(type) {
	case nil:
		return nil
	case json.Number, time.Time:
		return tv
	case string:
		return transform(strings.ToValidUTF8(tv, "\uFFFD"))
	case []string:
		cp := make([]string, len(tv))
		for i, item := range tv {
			cp[i] = transform(strings.ToValidUTF8(item, "\uFFFD"))
		}
		return cp
	case []any:
		cp := make([]any, len(tv))
		for i, item := range tv {
			cp[i] = TransformJSONValue(item, transform)
		}
		return cp
	case map[string]any:
		cp := make(map[string]any, len(tv))
		for k, val := range tv {
			nk := transform(strings.ToValidUTF8(k, "\uFFFD"))
			if isSensitiveKey(k) {
				cp[nk] = "[REDACTED]"
				continue
			}
			cp[nk] = TransformJSONValue(val, transform)
		}
		return cp
	case map[string]string:
		cp := make(map[string]string, len(tv))
		for k, val := range tv {
			nk := transform(strings.ToValidUTF8(k, "\uFFFD"))
			if isSensitiveKey(k) {
				cp[nk] = "[REDACTED]"
				continue
			}
			cp[nk] = transform(strings.ToValidUTF8(val, "\uFFFD"))
		}
		return cp
	case error:
		return transform(strings.ToValidUTF8(tv.Error(), "\uFFFD"))
	case fmt.Stringer:
		return transform(strings.ToValidUTF8(tv.String(), "\uFFFD"))
	default:
		return v
	}
}

func stringField(obj map[string]any, key string) (string, bool) {
	v, ok := obj[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// NewJSONLogHandler returns a slog.Handler writing redacted unified JSONL with UTC RFC3339Nano
// timestamps, lowercase 4-value levels, and source="kura".
func NewJSONLogHandler(w io.Writer, level slog.Leveler) slog.Handler {
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 {
				switch a.Key {
				case slog.TimeKey:
					if a.Value.Kind() == slog.KindTime {
						return slog.String(slog.TimeKey, a.Value.Time().UTC().Format(time.RFC3339Nano))
					}
				case slog.LevelKey:
					if lvl, ok := a.Value.Any().(slog.Level); ok {
						return slog.String(slog.LevelKey, slogLevelToString(lvl))
					}
				}
			}
			if isSensitiveKey(a.Key) {
				return slog.String(a.Key, "[REDACTED]")
			}
			for _, g := range groups {
				if isSensitiveKey(g) {
					return slog.String(a.Key, "[REDACTED]")
				}
			}
			switch a.Value.Kind() {
			case slog.KindString:
				a.Value = slog.StringValue(RedactSecrets(a.Value.String()))
			case slog.KindAny:
				a.Value = slog.AnyValue(TransformJSONValue(a.Value.Any(), RedactSecrets))
			}
			return a
		},
	})
	return h.WithAttrs([]slog.Attr{slog.String("source", LogSourceKura)})
}

func slogLevelToString(lvl slog.Level) string {
	switch {
	case lvl < slog.LevelInfo:
		return LogLevelDebug
	case lvl < slog.LevelWarn:
		return LogLevelInfo
	case lvl < slog.LevelError:
		return LogLevelWarn
	default:
		return LogLevelError
	}
}
