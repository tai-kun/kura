package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestNormalizeLogLevel(t *testing.T) {
	// Arrange
	cases := []struct {
		in   string
		want string
	}{
		{"DEBUG", LogLevelDebug},
		{"trace", LogLevelDebug},
		{"INFO", LogLevelInfo},
		{"notice", LogLevelInfo},
		{"", LogLevelInfo},
		{"WARN", LogLevelWarn},
		{"warning", LogLevelWarn},
		{"WARNING", LogLevelWarn},
		{"ERROR", LogLevelError},
		{"err", LogLevelError},
		{"critical", LogLevelError},
		{"FATAL", LogLevelError},
		{"unknown", LogLevelInfo},
	}

	// Act & Assert
	for _, tc := range cases {
		if got := NormalizeLogLevel(tc.in); got != tc.want {
			t.Errorf("NormalizeLogLevel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatJSONLogEntry_RedactsAndTruncatesLongUTF8Message(t *testing.T) {
	// Arrange
	longMsg := "token=supersecret123 " + strings.Repeat("日本語テスト", 4000)

	// Act
	line := FormatJSONLogEntry(JSONLogEntry{
		Time:   "2026-12-10T12:00:00+09:00",
		Level:  "WARNING",
		Source: "restic",
		Event:  "file_error",
		Item:   "/tmp/client_secret=leak999",
		Msg:    longMsg,
		Attrs:  map[string]any{"hint": "password=mySecretPass"},
	})

	// Assert
	if !json.Valid([]byte(line)) {
		t.Fatalf("expected valid JSON, got %q", line)
	}
	if !utf8.ValidString(line) {
		t.Fatalf("expected valid UTF-8")
	}
	for _, leaked := range []string{"supersecret123", "leak999", "mySecretPass"} {
		if strings.Contains(line, leaked) {
			t.Fatalf("expected %q to be redacted in %s", leaked, line)
		}
	}
	var entry JSONLogEntry
	if err := json.Unmarshal([]byte(line), &entry); err != nil {
		t.Fatalf("unmarshal entry: %v", err)
	}
	if entry.Time != "2026-12-10T03:00:00Z" {
		t.Fatalf("expected UTC RFC3339Nano time, got %q", entry.Time)
	}
	if entry.Level != LogLevelWarn {
		t.Fatalf("expected level %q, got %q", LogLevelWarn, entry.Level)
	}
	if len(entry.Msg) > maxJSONLogMessageBytes {
		t.Fatalf("expected msg truncated to <= %d bytes, got %d", maxJSONLogMessageBytes, len(entry.Msg))
	}
	if !strings.HasSuffix(entry.Msg, "...") {
		t.Fatalf("expected truncated msg to end with ellipsis")
	}
}

func TestJSONLogBuffer_HeadTailNeverSplitsLines(t *testing.T) {
	// Arrange
	buf := NewJSONLogBuffer(350, 350)

	// Act
	for i := range 40 {
		buf.WriteEntry(JSONLogEntry{
			Level:  LogLevelInfo,
			Source: LogSourceRestic,
			Event:  "check",
			Msg:    fmt.Sprintf("check line number %03d", i),
		})
	}
	out := buf.String()

	// Assert
	lines := strings.Split(out, "\n")
	if len(lines) < 3 {
		t.Fatalf("expected head + marker + tail lines, got %d", len(lines))
	}
	foundTruncated := false
	for i, l := range lines {
		if !json.Valid([]byte(l)) {
			t.Fatalf("line %d is not valid JSON: %q", i, l)
		}
		var e JSONLogEntry
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("unmarshal line %d: %v", i, err)
		}
		if e.Event == "log_truncated" {
			foundTruncated = true
			if e.Attrs["omitted_lines"] == nil || e.Attrs["omitted_bytes"] == nil {
				t.Fatalf("expected omitted_lines and omitted_bytes in attrs, got %+v", e.Attrs)
			}
		}
	}
	if !foundTruncated {
		t.Fatalf("expected log_truncated marker line in output:\n%s", out)
	}
	if !strings.Contains(lines[0], "check line number 000") {
		t.Fatalf("expected head line preserved, got %q", lines[0])
	}
	if !strings.Contains(lines[len(lines)-1], "check line number 039") {
		t.Fatalf("expected tail line preserved, got %q", lines[len(lines)-1])
	}
}

func TestNormalizeJSONL_MixedFormats(t *testing.T) {
	// Arrange
	fallback := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	raw := strings.Join([]string{
		`{"time":"2026-12-10T10:00:01Z","level":"INFO","source":"kura","msg":"already unified token=abc123"}`,
		`{"level":"notice","msg":"Copied (new)","object":"data/a.pack","source":"operations/copy.go:100","stats":{"bytes":128,"transfers":1},"time":"2026-12-10T19:00:02+09:00"}`,
		`{"message_type":"error","error":{"message":"permission denied"},"item":"/secret/file"}`,
		`plain legacy text with client_secret=xyz987`,
	}, "\n")

	// Act
	out := NormalizeJSONL(raw, LogSourceLegacy, LogLevelInfo, fallback)

	// Assert
	lines := strings.Split(out, "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 normalized lines, got %d:\n%s", len(lines), out)
	}
	for _, leaked := range []string{"abc123", "xyz987"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("expected secret %q redacted in:\n%s", leaked, out)
		}
	}

	var entries [4]JSONLogEntry
	for i, l := range lines {
		if !json.Valid([]byte(l)) {
			t.Fatalf("line %d invalid JSON: %q", i, l)
		}
		if err := json.Unmarshal([]byte(l), &entries[i]); err != nil {
			t.Fatalf("unmarshal line %d: %v", i, err)
		}
	}

	if entries[0].Source != LogSourceKura || entries[0].Level != LogLevelInfo {
		t.Fatalf("unexpected unified entry: %+v", entries[0])
	}
	if entries[1].Source != LogSourceRclone || entries[1].Level != LogLevelInfo || entries[1].Event != "stats" || entries[1].Item != "data/a.pack" {
		t.Fatalf("unexpected rclone entry: %+v", entries[1])
	}
	if entries[1].Attrs["stats"] == nil {
		t.Fatalf("expected rclone stats preserved in attrs: %+v", entries[1])
	}
	if entries[2].Source != LogSourceRestic || entries[2].Level != LogLevelError || entries[2].Event != "file_error" || entries[2].Item != "/secret/file" {
		t.Fatalf("unexpected restic entry: %+v", entries[2])
	}
	if entries[3].Source != LogSourceLegacy || entries[3].Event != "raw_line" {
		t.Fatalf("unexpected legacy raw_line entry: %+v", entries[3])
	}
}

func TestRedactJSONL_PreservesValidJSONWithKVSecrets(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(42, 2026))
	secrets := []string{
		"token=abcSecret123",
		"client_secret=xyzSecret456",
		`password="quotedSecret789"`,
		`access_token:ya29.secretAccessToken000`,
		"Bearer 1//refreshSecretToken111",
		`https://alice:hunter2@example.com/repo`,
	}
	leakedMarkers := []string{
		"abcSecret123",
		"xyzSecret456",
		"quotedSecret789",
		"ya29.secretAccessToken000",
		"1//refreshSecretToken111",
		"hunter2",
	}

	// Act & Assert
	for i := range 100 {
		s1 := secrets[rng.IntN(len(secrets))]
		s2 := secrets[rng.IntN(len(secrets))]
		line := fmt.Sprintf(`{"time":"2026-12-10T00:00:00Z","level":"error","source":"kura","msg":"failed %s and %s","attrs":{"nested":["%s",{"k":"%s"}],"count":%d}}`,
			strings.ReplaceAll(s1, `"`, `\"`),
			strings.ReplaceAll(s2, `"`, `\"`),
			strings.ReplaceAll(s1, `"`, `\"`),
			strings.ReplaceAll(s2, `"`, `\"`),
			i,
		)
		out := RedactJSONL(line, RedactSecrets)
		if !json.Valid([]byte(out)) {
			t.Fatalf("case %d: RedactJSONL broke JSON syntax:\ninput:  %s\noutput: %s", i, line, out)
		}
		for _, leaked := range leakedMarkers {
			if strings.Contains(out, leaked) {
				t.Fatalf("case %d: leaked secret %q in %s", i, leaked, out)
			}
		}
	}
}

func TestTruncateJSONL_PropertyBasedInvariants(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(99, 2026))
	fragments := []string{
		"ok",
		"日本語マルチバイト文字列テスト",
		"file read error: permission denied",
		`quote " and backslash \ test`,
		strings.Repeat("x", 120),
		strings.Repeat("あ", 45),
	}
	limits := []int{0, 1, 10, 50, 120, 200, 350, 600, 1024, 4096}

	// Act & Assert
	for iter := range 150 {
		lineCount := 1 + rng.IntN(30)
		var lines []string
		for range lineCount {
			frag := fragments[rng.IntN(len(fragments))]
			if rng.IntN(4) == 0 {
				lines = append(lines, frag)
			} else {
				lines = append(lines, FormatJSONLogEntry(JSONLogEntry{
					Level:  LogLevelInfo,
					Source: LogSourceRestic,
					Event:  "check",
					Msg:    frag,
				}))
			}
		}
		input := strings.Join(lines, "\n")
		maxBytes := limits[rng.IntN(len(limits))]

		out := TruncateJSONL(input, maxBytes)
		if len(out) > maxBytes {
			t.Fatalf("iter %d: len(out)=%d exceeds maxBytes=%d", iter, len(out), maxBytes)
		}
		if !utf8.ValidString(out) {
			t.Fatalf("iter %d: output is not valid UTF-8", iter)
		}
		if out != "" {
			for idx, l := range strings.Split(out, "\n") {
				if !json.Valid([]byte(l)) {
					t.Fatalf("iter %d line %d: invalid JSON %q", iter, idx, l)
				}
			}
		}
	}
}

func TestNewJSONLogHandler_SchemaAndRedaction(t *testing.T) {
	// Arrange
	var buf bytes.Buffer
	logger := slog.New(NewJSONLogHandler(&buf, slog.LevelDebug))

	// Act
	logger.Warn("sync warning token=secretTok123", "event", "sync", "error", errors.New("client_secret=secretCli456"))

	// Assert
	out := strings.TrimSpace(buf.String())
	if !json.Valid([]byte(out)) {
		t.Fatalf("expected valid JSON output, got %q", out)
	}
	for _, leaked := range []string{"secretTok123", "secretCli456"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("expected %q to be redacted in %s", leaked, out)
		}
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(out), &obj); err != nil {
		t.Fatalf("unmarshal log line: %v", err)
	}
	if obj["level"] != LogLevelWarn {
		t.Fatalf("expected level=%q, got %v", LogLevelWarn, obj["level"])
	}
	if obj["source"] != LogSourceKura {
		t.Fatalf("expected source=%q, got %v", LogSourceKura, obj["source"])
	}
	ts, _ := obj["time"].(string)
	parsed, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		t.Fatalf("expected RFC3339Nano time, got %q: %v", ts, err)
	}
	if parsed.Location() != time.UTC && !strings.HasSuffix(ts, "Z") {
		t.Fatalf("expected UTC time, got %q", ts)
	}
}

type dummyStringer struct {
	val string
}

func (d dummyStringer) String() string { return d.val }

func TestIsUnifiedJSONL(t *testing.T) {
	// Arrange
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", true},
		{"valid_unified", `{"time":"2026-12-10T00:00:00Z","level":"info","source":"kura","msg":"ok"}`, true},
		{"uppercase_level", `{"time":"2026-12-10T00:00:00Z","level":"INFO","source":"kura","msg":"ok"}`, false},
		{"non_unified_source", `{"time":"2026-12-10T00:00:00Z","level":"info","source":"operations/copy.go:10","msg":"ok"}`, false},
		{"missing_fields", `{"foo":"bar"}`, false},
		{"empty_time", `{"time":"","level":"info","source":"kura","msg":"ok"}`, false},
		{"plain_text", "not json at all", false},
	}

	// Act & Assert
	for _, tc := range cases {
		if got := IsUnifiedJSONL(tc.in); got != tc.want {
			t.Errorf("%s: IsUnifiedJSONL() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTransformJSONValue_SensitiveKeysMapKeysAndTypes(t *testing.T) {
	// Arrange
	in := map[string]any{
		"password":              "dummy-pass-val-123",
		"CLIENT_SECRET":         map[string]any{"raw": "dummy-nested-secret-456"},
		"X-API-Key":             "testkey1111",
		"token=dummy-key-leak1": "normal-value",
		"strMap": map[string]string{
			"Authorization": "dummy-auth-val",
			"safe":          "secret=dummy-inline-val",
		},
		"anySlice": []any{
			"password=dummy-slice-pass",
			errors.New("token=dummy-err-tok"),
			dummyStringer{val: "client_secret=dummy-str-sec"},
			json.Number("42"),
		},
		"count": json.Number("128"),
	}

	// Act
	got, ok := TransformJSONValue(in, RedactSecrets).(map[string]any)

	// Assert
	if !ok {
		t.Fatalf("expected map[string]any result")
	}
	if got["password"] != "[REDACTED]" {
		t.Fatalf("expected password redacted, got %v", got["password"])
	}
	if got["CLIENT_SECRET"] != "[REDACTED]" {
		t.Fatalf("expected CLIENT_SECRET redacted, got %v", got["CLIENT_SECRET"])
	}
	if got["X-API-Key"] != "[REDACTED]" {
		t.Fatalf("expected X-API-Key redacted, got %v", got["X-API-Key"])
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal transformed value: %v", err)
	}
	s := string(encoded)
	for _, leaked := range []string{
		"dummy-pass-val-123",
		"dummy-nested-secret-456",
		"testkey1111",
		"dummy-key-leak1",
		"dummy-auth-val",
		"dummy-inline-val",
		"dummy-slice-pass",
		"dummy-err-tok",
		"dummy-str-sec",
	} {
		if strings.Contains(s, leaked) {
			t.Fatalf("expected %q redacted in %s", leaked, s)
		}
	}
	if num, ok := got["count"].(json.Number); !ok || num.String() != "128" {
		t.Fatalf("expected json.Number preserved, got %T (%v)", got["count"], got["count"])
	}
}

func TestNewJSONLogHandler_SensitiveKeyAndAnyAttr(t *testing.T) {
	// Arrange
	var buf bytes.Buffer
	logger := slog.New(NewJSONLogHandler(&buf, slog.LevelDebug))

	// Act
	logger.Info(
		"config loaded",
		"password", "dummy-pw-111",
		"X-Auth-Token", "dummy-xauth-222",
		slog.Group("credentials", slog.String("user", "dummy-user-333")),
		"payload", map[string]any{
			"api_key": "dummy-api-444",
			"list":    []any{"secret=dummy-list-555"},
		},
	)

	// Assert
	out := strings.TrimSpace(buf.String())
	if !json.Valid([]byte(out)) {
		t.Fatalf("expected valid JSON, got %q", out)
	}
	for _, leaked := range []string{"dummy-pw-111", "dummy-xauth-222", "dummy-user-333", "dummy-api-444", "dummy-list-555"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("expected %q redacted in %s", leaked, out)
		}
	}
}

func TestJSONLogBuffer_RespectsTotalBudgetAndNoDoubleTruncation(t *testing.T) {
	// Arrange
	const headLimit = 400
	const tailLimit = 600
	const totalLimit = headLimit + tailLimit
	buf := NewJSONLogBuffer(headLimit, tailLimit)

	// Act
	for i := range 80 {
		buf.WriteEntry(JSONLogEntry{
			Level:  LogLevelInfo,
			Source: LogSourceRestic,
			Event:  "check",
			Msg:    fmt.Sprintf("entry %03d payload %s", i, strings.Repeat("a", 40)),
		})
	}
	out := buf.String()

	// Assert
	if len(out) > totalLimit {
		t.Fatalf("expected len(out) <= %d, got %d", totalLimit, len(out))
	}
	if !IsUnifiedJSONL(out) {
		t.Fatalf("expected unified JSONL output")
	}
	if count := strings.Count(out, `"event":"log_truncated"`); count != 1 {
		t.Fatalf("expected exactly 1 log_truncated marker, got %d", count)
	}
	reTruncated := TruncateJSONL(out, totalLimit)
	if count := strings.Count(reTruncated, `"event":"log_truncated"`); count != 1 {
		t.Fatalf("expected no double log_truncated marker after TruncateJSONL, got %d", count)
	}
}

func TestNormalizeJSONL_EdgeCases(t *testing.T) {
	// Arrange
	fallback := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	upperSourceLine := `{"time":"2026-12-10T12:00:01Z","level":"WARN","source":"KURA","msg":"uppercase source"}`
	genericObjectLine := `{"object":"not-rclone-item","msg":"generic message"}`
	rcloneStatsLine := `{"stats":{"bytes":512,"transfers":1},"msg":"transferring"}`

	// Act
	normUpper := NormalizeJSONLLine(upperSourceLine, LogSourceLegacy, LogLevelInfo, "", "", fallback)
	normGeneric := NormalizeJSONLLine(genericObjectLine, LogSourceLegacy, LogLevelInfo, "", "", fallback)
	normRclone := NormalizeJSONLLine(rcloneStatsLine, LogSourceLegacy, LogLevelInfo, "", "", fallback)
	oversizedLine := FormatJSONLogEntry(JSONLogEntry{
		Level:  LogLevelError,
		Source: LogSourceRestic,
		Item:   strings.Repeat("p", maxJSONLogItemBytes+2000),
		Msg:    strings.Repeat(`"quoted"`, 3000),
		Attrs:  map[string]any{"blob": strings.Repeat("z", maxJSONLogLineBytes+4000)},
	})

	// Assert
	var upperEntry, genericEntry, rcloneEntry, oversizedEntry JSONLogEntry
	if err := json.Unmarshal([]byte(normUpper), &upperEntry); err != nil {
		t.Fatalf("unmarshal upper: %v", err)
	}
	if upperEntry.Source != LogSourceKura || upperEntry.Level != LogLevelWarn {
		t.Fatalf("expected uppercase source normalized to kura/warn, got %+v", upperEntry)
	}
	if err := json.Unmarshal([]byte(normGeneric), &genericEntry); err != nil {
		t.Fatalf("unmarshal generic: %v", err)
	}
	if genericEntry.Source != LogSourceLegacy {
		t.Fatalf("expected generic object with 'object' key not misclassified as rclone, got source=%q", genericEntry.Source)
	}
	if err := json.Unmarshal([]byte(normRclone), &rcloneEntry); err != nil {
		t.Fatalf("unmarshal rclone: %v", err)
	}
	if rcloneEntry.Source != LogSourceRclone || rcloneEntry.Event != "stats" {
		t.Fatalf("expected rclone stats object classified as rclone/stats, got %+v", rcloneEntry)
	}
	if len(oversizedLine) > maxJSONLogLineBytes {
		t.Fatalf("expected oversized single JSONL line <= %d bytes, got %d", maxJSONLogLineBytes, len(oversizedLine))
	}
	if err := json.Unmarshal([]byte(oversizedLine), &oversizedEntry); err != nil {
		t.Fatalf("unmarshal oversized: %v", err)
	}
	if len(oversizedEntry.Item) > maxJSONLogItemBytes {
		t.Fatalf("expected Item truncated to <= %d bytes, got %d", maxJSONLogItemBytes, len(oversizedEntry.Item))
	}
}

func TestDetailLogContainsMessage_HandlesJSONEscapes(t *testing.T) {
	// Arrange
	errMsg := "ENGINE_FAILED: open \"C:\\data\\file\"\npermission denied"
	errLine := FormatJSONLogEntry(JSONLogEntry{
		Level:  LogLevelError,
		Source: LogSourceKura,
		Event:  "run_error",
		Msg:    errMsg,
	})
	infoLine := FormatJSONLogEntry(JSONLogEntry{
		Level:  LogLevelInfo,
		Source: LogSourceKura,
		Event:  "info",
		Msg:    errMsg,
	})

	// Act & Assert
	if !DetailLogContainsMessage(errLine, errMsg) {
		t.Fatalf("expected DetailLogContainsMessage to match JSON-escaped error msg")
	}
	if DetailLogContainsMessage(infoLine, errMsg) {
		t.Fatalf("expected DetailLogContainsMessage to ignore info-level lines")
	}
	if DetailLogContainsMessage(errLine, "different error message") {
		t.Fatalf("expected DetailLogContainsMessage to return false for non-matching message")
	}
}

func TestNormalizeJSONL_UnwrapsDoubleWrappedLegacyJSONL(t *testing.T) {
	// Arrange
	fallback := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	innerUnified := `{"time":"2026-12-12T09:00:01Z","level":"warn","source":"rclone","event":"sync","msg":"retrying upload","attrs":{"attempt":2}}`
	wrappedUnified, _ := json.Marshal(JSONLogEntry{
		Time:   "2026-12-12T10:00:00Z",
		Level:  LogLevelInfo,
		Source: LogSourceLegacy,
		Event:  "raw_line",
		Msg:    innerUnified,
	})
	innerRestic := `{"message_type":"error","item":"/data/secret.txt","error":{"message":"permission denied"}}`
	wrappedRestic, _ := json.Marshal(JSONLogEntry{
		Time:   "2026-12-12T10:00:02Z",
		Level:  LogLevelInfo,
		Source: LogSourceLegacy,
		Event:  "raw_line",
		Msg:    innerRestic,
	})
	multiInner := `{"time":"2026-12-12T09:00:03Z","level":"info","source":"kura","msg":"line one"}` + "\n" +
		`{"time":"2026-12-12T09:00:04Z","level":"error","source":"rclone","msg":"line two"}`
	wrappedMulti, _ := json.Marshal(JSONLogEntry{
		Time:   "2026-12-12T10:00:05Z",
		Level:  LogLevelInfo,
		Source: LogSourceLegacy,
		Event:  "raw_line",
		Msg:    multiInner,
	})

	// Act & Assert: IsUnifiedJSONL flags wrapped entries for re-normalization
	if IsUnifiedJSONL(string(wrappedUnified)) {
		t.Fatalf("expected double-wrapped legacy JSONL to return false from IsUnifiedJSONL")
	}

	raw := strings.Join([]string{string(wrappedUnified), string(wrappedRestic), string(wrappedMulti)}, "\n")
	out := NormalizeJSONL(raw, LogSourceLegacy, LogLevelInfo, fallback)
	if !IsUnifiedJSONL(out) {
		t.Fatalf("expected unwrapped output to be unified JSONL, got %q", out)
	}

	lines := strings.Split(out, "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 unwrapped lines, got %d: %q", len(lines), out)
	}

	entries := make([]JSONLogEntry, 0, len(lines))
	for _, line := range lines {
		var e JSONLogEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("unmarshal unwrapped line: %v", err)
		}
		entries = append(entries, e)
	}

	if entries[0].Source != LogSourceRclone || entries[0].Level != LogLevelWarn || entries[0].Msg != "retrying upload" || entries[0].Time != "2026-12-12T09:00:01Z" {
		t.Fatalf("unexpected unwrapped unified entry: %+v", entries[0])
	}
	if entries[1].Source != LogSourceRestic || entries[1].Level != LogLevelError || entries[1].Msg != "permission denied" || entries[1].Item != "/data/secret.txt" {
		t.Fatalf("unexpected unwrapped restic entry: %+v", entries[1])
	}
	if entries[2].Source != LogSourceKura || entries[2].Msg != "line one" {
		t.Fatalf("unexpected unwrapped multi line 1: %+v", entries[2])
	}
	if entries[3].Source != LogSourceRclone || entries[3].Level != LogLevelError || entries[3].Msg != "line two" {
		t.Fatalf("unexpected unwrapped multi line 2: %+v", entries[3])
	}

	// Direct FormatJSONLogEntry also respects inner JSONL
	direct := FormatJSONLogEntry(JSONLogEntry{
		Source: LogSourceLegacy,
		Event:  "raw_line",
		Msg:    innerUnified,
	})
	var directEntry JSONLogEntry
	if err := json.Unmarshal([]byte(direct), &directEntry); err != nil {
		t.Fatalf("unmarshal direct entry: %v", err)
	}
	if directEntry.Source != LogSourceRclone || directEntry.Level != LogLevelWarn || directEntry.Msg != "retrying upload" {
		t.Fatalf("expected FormatJSONLogEntry to respect inner JSONL, got %+v", directEntry)
	}
}
