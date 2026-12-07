//declscope:namespace restic

package engine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tai-kun/kura/internal/core/domain"
)

type backupEventKind int

const (
	backupEventUnknown backupEventKind = iota
	backupEventStatus
	backupEventSummary
	backupEventError
)

type backupEvent struct {
	kind     backupEventKind
	progress domain.Progress
	summary  domain.BackupResult
	errorMsg string
}

func parseBackupNDJSONLine(line string) (backupEvent, error) {
	return parseBackupNDJSONBytes([]byte(line))
}

func parseBackupNDJSONBytes(line []byte) (backupEvent, error) {
	var raw struct {
		MessageType         string   `json:"message_type"`
		PercentDone         float64  `json:"percent_done"`
		TotalBytes          int64    `json:"total_bytes"`
		BytesDone           int64    `json:"bytes_done"`
		SecondsElapsed      int64    `json:"seconds_elapsed"`
		CurrentFiles        []string `json:"current_files"`
		SnapshotID          string   `json:"snapshot_id"`
		FilesNew            int64    `json:"files_new"`
		FilesChanged        int64    `json:"files_changed"`
		FilesUnmodified     int64    `json:"files_unmodified"`
		DataAdded           int64    `json:"data_added"`
		TotalBytesProcessed int64    `json:"total_bytes_processed"`
		Item                string   `json:"item"`
		Error               struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &raw); err != nil {
		return backupEvent{}, err
	}
	switch raw.MessageType {
	case "status":
		var current string
		if len(raw.CurrentFiles) > 0 {
			current = raw.CurrentFiles[0]
		}
		var speed int64
		if raw.SecondsElapsed > 0 {
			speed = raw.BytesDone / raw.SecondsElapsed
		}
		return backupEvent{
			kind: backupEventStatus,
			progress: domain.Progress{
				Percent: raw.PercentDone * 100, BytesDone: raw.BytesDone, BytesTotal: raw.TotalBytes,
				CurrentFile: current, SpeedBps: speed,
			},
		}, nil
	case "summary":
		return backupEvent{
			kind: backupEventSummary,
			summary: domain.BackupResult{
				SnapshotID: raw.SnapshotID, FilesNew: raw.FilesNew, FilesChanged: raw.FilesChanged,
				FilesUnmodified: raw.FilesUnmodified, BytesAdded: raw.DataAdded, BytesProcessed: raw.TotalBytesProcessed,
			},
		}, nil
	case "error":
		msg := raw.Error.Message
		if raw.Item != "" {
			msg = raw.Item + ": " + msg
		}
		return backupEvent{kind: backupEventError, errorMsg: msg}, nil
	default:
		return backupEvent{kind: backupEventUnknown}, nil
	}
}

type rawSnapshot struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Username string    `json:"username"`
	Paths    []string  `json:"paths"`
	Tags     []string  `json:"tags"`
	Summary  *struct {
		TotalBytesProcessed int64 `json:"total_bytes_processed"`
	} `json:"summary"`
}

func (r rawSnapshot) toDomain() domain.SnapshotInfo {
	var size int64
	if r.Summary != nil {
		size = r.Summary.TotalBytesProcessed
	}
	shortID := r.ShortID
	if shortID == "" && len(r.ID) >= 8 {
		shortID = r.ID[:8]
	}
	return domain.SnapshotInfo{
		ID: r.ID, ShortID: shortID, Time: r.Time, Hostname: r.Hostname,
		Username: r.Username, Paths: r.Paths, Tags: r.Tags, Size: size,
	}
}

type rawForgetGroup struct {
	Keep   []rawSnapshot `json:"keep"`
	Remove []rawSnapshot `json:"remove"`
}

func parseSnapshotsJSON(data []byte) ([]domain.SnapshotInfo, error) {
	return parseSnapshotsJSONWithMeta(data, false)
}

func parseSnapshotsJSONWithMeta(data []byte, truncated bool) ([]domain.SnapshotInfo, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var raw []rawSnapshot
	err := json.Unmarshal(trimmed, &raw)
	if err != nil {
		if extracted, ok := extractJSONArray(trimmed); ok {
			if uErr := json.Unmarshal(extracted, &raw); uErr == nil {
				err = nil
			}
		}
	}
	if err != nil {
		var ndjson []rawSnapshot
		forEachTrimmedLine(trimmed, func(line []byte) bool {
			if len(line) < 2 {
				return true
			}
			switch line[0] {
			case '[':
				var arr []rawSnapshot
				if uErr := json.Unmarshal(line, &arr); uErr == nil {
					ndjson = append(ndjson, arr...)
				}
			case '{':
				var item rawSnapshot
				if uErr := json.Unmarshal(line, &item); uErr == nil && (item.ID != "" || item.ShortID != "") {
					ndjson = append(ndjson, item)
				}
			}
			return true
		})
		if len(ndjson) > 0 {
			raw = ndjson
			err = nil
		}
	}
	if err != nil {
		return nil, wrapJSONParseError("snapshots", trimmed, truncated, err)
	}
	out := make([]domain.SnapshotInfo, len(raw))
	for i, item := range raw {
		out[i] = item.toDomain()
	}
	return out, nil
}

func parseForgetJSON(data []byte) (domain.ForgetResult, error) {
	return parseForgetJSONWithMeta(data, false)
}

func parseForgetJSONWithMeta(data []byte, truncated bool) (domain.ForgetResult, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return domain.ForgetResult{}, nil
	}
	var groups []rawForgetGroup
	err := json.Unmarshal(trimmed, &groups)
	if err != nil {
		if extracted, ok := extractJSONArray(trimmed); ok {
			if uErr := json.Unmarshal(extracted, &groups); uErr == nil {
				err = nil
			}
		}
	}
	if err != nil {
		var ndjson []rawForgetGroup
		forEachTrimmedLine(trimmed, func(line []byte) bool {
			if len(line) < 2 {
				return true
			}
			switch line[0] {
			case '[':
				var arr []rawForgetGroup
				if uErr := json.Unmarshal(line, &arr); uErr == nil {
					ndjson = append(ndjson, arr...)
				}
			case '{':
				var g rawForgetGroup
				if uErr := json.Unmarshal(line, &g); uErr == nil && (len(g.Keep) > 0 || len(g.Remove) > 0) {
					ndjson = append(ndjson, g)
				}
			}
			return true
		})
		if len(ndjson) > 0 {
			groups = ndjson
			err = nil
		}
	}
	if err != nil {
		return domain.ForgetResult{}, wrapJSONParseError("forget", trimmed, truncated, err)
	}
	var res domain.ForgetResult
	for _, g := range groups {
		for _, s := range g.Keep {
			res.KeptSnapshots = append(res.KeptSnapshots, s.toDomain())
		}
		for _, s := range g.Remove {
			res.RemovedSnapshots = append(res.RemovedSnapshots, s.toDomain())
		}
	}
	return res, nil
}

func extractJSONArray(data []byte) ([]byte, bool) {
	start := bytes.IndexByte(data, '[')
	end := bytes.LastIndexByte(data, ']')
	if start < 0 || end <= start {
		return nil, false
	}
	return data[start : end+1], true
}

func wrapJSONParseError(subcmd string, data []byte, truncated bool, err error) error {
	const maxPreviewBytes = 256
	redacted := domain.RedactSecrets(strings.TrimSpace(string(data)))
	preview := truncateUTF8Bytes(redacted, maxPreviewBytes)
	truncNote := ""
	if truncated {
		truncNote = ", truncated=true"
	}
	detail := fmt.Sprintf("parse restic %s JSON (len=%d%s, preview=%q): %v", subcmd, len(data), truncNote, preview, err)
	return domain.WrapCodedError(domain.ErrCodeEngineFailed, err, map[string]any{"detail": detail})
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

type rawListFileNode struct {
	StructType  string    `json:"struct_type"`
	MessageType string    `json:"message_type"`
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	Path        string    `json:"path"`
	Size        int64     `json:"size"`
	MTime       time.Time `json:"mtime"`
	Mode        uint32    `json:"mode"`
}

func parseListFilesNDJSON(data []byte) []domain.FileEntry {
	entries := make([]domain.FileEntry, 0, bytes.Count(data, []byte{'\n'})+1)
	var raw rawListFileNode
	forEachTrimmedLine(data, func(line []byte) bool {
		if entry, isNode, fastOK := fastParseListFileLine(line); fastOK {
			if isNode {
				entries = append(entries, entry)
			}
			return true
		}
		raw = rawListFileNode{}
		if err := json.Unmarshal(line, &raw); err == nil && (raw.StructType == "node" || raw.MessageType == "node") {
			entries = append(entries, domain.FileEntry{
				Name: raw.Name, Type: raw.Type, Path: raw.Path, Size: raw.Size, MTime: raw.MTime, Mode: raw.Mode,
			})
		}
		return true
	})
	return entries
}

type rawDiffLine struct {
	MessageType string `json:"message_type"`
	Path        string `json:"path"`
	Modifier    string `json:"modifier"`
	SizeDiff    int64  `json:"size_diff"`
}

func parseDiffJSON(data []byte) []domain.DiffEntry {
	entries := make([]domain.DiffEntry, 0, bytes.Count(data, []byte{'\n'})+1)
	var raw rawDiffLine
	forEachTrimmedLine(data, func(line []byte) bool {
		if entry, isChange, fastOK := fastParseDiffLine(line); fastOK {
			if isChange {
				entries = append(entries, entry)
			}
			return true
		}
		raw = rawDiffLine{}
		if err := json.Unmarshal(line, &raw); err == nil && raw.MessageType == "change" {
			entries = append(entries, domain.DiffEntry{Path: raw.Path, Modifier: raw.Modifier, SizeDiff: raw.SizeDiff})
		}
		return true
	})
	return entries
}

func forEachTrimmedLine(data []byte, fn func([]byte) bool) {
	for rem := data; len(rem) > 0; {
		var line []byte
		if idx := bytes.IndexByte(rem, '\n'); idx >= 0 {
			line = rem[:idx]
			rem = rem[idx+1:]
		} else {
			line = rem
			rem = nil
		}
		if line = bytes.TrimSpace(line); len(line) > 0 && !fn(line) {
			return
		}
	}
}

func skipJSONSpaces(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	return i
}

func scanFlatJSONString(b []byte, i int) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, i, false
	}
	start := i + 1
	for j := start; j < len(b); j++ {
		if b[j] == '\\' || b[j] < 0x20 {
			return nil, i, false
		}
		if b[j] == '"' {
			return b[start:j], j + 1, true
		}
	}
	return nil, i, false
}

func scanFlatJSONObject(line []byte, visit func(key, val []byte, isStr bool) bool) bool {
	if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' || bytes.IndexByte(line, '\\') >= 0 {
		return false
	}
	i := skipJSONSpaces(line, 1)
	for i < len(line) {
		if line[i] == '}' {
			return i == len(line)-1
		}
		key, next, ok := scanFlatJSONString(line, i)
		if !ok {
			return false
		}
		i = skipJSONSpaces(line, next)
		if i >= len(line) || line[i] != ':' {
			return false
		}
		i = skipJSONSpaces(line, i+1)
		if i >= len(line) {
			return false
		}
		var (
			val   []byte
			isStr bool
		)
		switch line[i] {
		case '"':
			val, i, ok = scanFlatJSONString(line, i)
			if !ok {
				return false
			}
			isStr = true
		case '{', '[':
			return false
		default:
			start := i
			for i < len(line) && line[i] != ',' && line[i] != '}' && line[i] != ' ' && line[i] != '\t' && line[i] != '\r' && line[i] != '\n' {
				i++
			}
			if i == start {
				return false
			}
			val = line[start:i]
		}
		if !visit(key, val, isStr) {
			return false
		}
		i = skipJSONSpaces(line, i)
		if i < len(line) && line[i] == ',' {
			i = skipJSONSpaces(line, i+1)
		}
	}
	return false
}

func parseFastInt64(b []byte) (int64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg, i := false, 0
	if b[0] == '-' {
		neg, i = true, 1
	}
	start := i
	var val uint64
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		val = val*10 + uint64(b[i]-'0')
		i++
	}
	if i == start || i != len(b) || i-start > 18 {
		return 0, false
	}
	if neg {
		return -int64(val), true
	}
	return int64(val), true
}

func parseFastRFC3339UTC(b []byte) (time.Time, bool) {
	if len(b) != 20 || b[4] != '-' || b[7] != '-' || b[10] != 'T' || b[13] != ':' || b[16] != ':' || b[19] != 'Z' {
		return time.Time{}, false
	}
	var d [7]int
	for idx, pos := range [7]int{0, 2, 5, 8, 11, 14, 17} {
		hi, lo := b[pos], b[pos+1]
		if hi < '0' || hi > '9' || lo < '0' || lo > '9' {
			return time.Time{}, false
		}
		d[idx] = int(hi-'0')*10 + int(lo-'0')
	}
	if d[2] < 1 || d[2] > 12 || d[3] < 1 || d[3] > 31 || d[4] > 23 || d[5] > 59 || d[6] > 59 {
		return time.Time{}, false
	}
	return time.Date(d[0]*100+d[1], time.Month(d[2]), d[3], d[4], d[5], d[6], 0, time.UTC), true
}

func fastParseListFileLine(line []byte) (domain.FileEntry, bool, bool) {
	var (
		entry  domain.FileEntry
		isNode bool
	)
	ok := scanFlatJSONObject(line, func(key, val []byte, isStr bool) bool {
		switch string(key) {
		case "struct_type", "message_type":
			if !isStr {
				return false
			}
			if string(val) == "node" {
				isNode = true
			}
		case "name":
			if !isStr {
				return false
			}
			entry.Name = string(val)
		case "type":
			if !isStr {
				return false
			}
			switch string(val) {
			case "file":
				entry.Type = "file"
			case "dir":
				entry.Type = "dir"
			case "symlink":
				entry.Type = "symlink"
			default:
				entry.Type = string(val)
			}
		case "path":
			if !isStr {
				return false
			}
			entry.Path = string(val)
		case "size":
			v, ok := parseFastInt64(val)
			if isStr || !ok {
				return false
			}
			entry.Size = v
		case "mode":
			v, ok := parseFastInt64(val)
			if isStr || !ok || v < 0 || v > 0xFFFFFFFF {
				return false
			}
			entry.Mode = uint32(v)
		case "mtime":
			if !isStr {
				return false
			}
			if t, ok := parseFastRFC3339UTC(val); ok {
				entry.MTime = t
			} else if t, err := time.Parse(time.RFC3339Nano, string(val)); err == nil {
				entry.MTime = t
			} else {
				return false
			}
		}
		return true
	})
	return entry, isNode, ok
}

func fastParseDiffLine(line []byte) (domain.DiffEntry, bool, bool) {
	var (
		entry    domain.DiffEntry
		isChange bool
	)
	ok := scanFlatJSONObject(line, func(key, val []byte, isStr bool) bool {
		switch string(key) {
		case "message_type":
			if !isStr {
				return false
			}
			isChange = string(val) == "change"
		case "path":
			if !isStr {
				return false
			}
			entry.Path = string(val)
		case "modifier":
			if !isStr {
				return false
			}
			switch string(val) {
			case "+":
				entry.Modifier = "+"
			case "-":
				entry.Modifier = "-"
			case "M":
				entry.Modifier = "M"
			case "U":
				entry.Modifier = "U"
			case "T":
				entry.Modifier = "T"
			default:
				entry.Modifier = string(val)
			}
		case "size_diff":
			v, ok := parseFastInt64(val)
			if isStr || !ok {
				return false
			}
			entry.SizeDiff = v
		}
		return true
	})
	return entry, isChange, ok
}

func parseDiffText(text string) []domain.DiffEntry {
	var entries []domain.DiffEntry
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		mod, rest, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		p := strings.TrimSpace(rest)
		if p != "" && isDiffModifier(mod) {
			entries = append(entries, domain.DiffEntry{Path: p, Modifier: mod})
		}
	}
	return entries
}

func isDiffModifier(s string) bool {
	if s == "" || len(s) > 4 {
		return false
	}
	for _, r := range s {
		switch r {
		case '+', '-', 'M', 'U', 'T', '?':
		default:
			return false
		}
	}
	return true
}
