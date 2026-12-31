//declscope:namespace restic

package engine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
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
	kind      backupEventKind
	progress  domain.Progress
	summary   domain.BackupResult
	errorMsg  string
	errorItem string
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
		return backupEvent{kind: backupEventError, errorMsg: msg, errorItem: raw.Item}, nil
	default:
		return backupEvent{kind: backupEventUnknown}, nil
	}
}

const (
	maxSnapshotPaths      = 64
	streamPreviewCapBytes = 1024
	maxErrorPreviewBytes  = 256
)

var truncatedPEMRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*$`)

type rawSnapshotSummary struct {
	TotalBytesProcessed int64 `json:"total_bytes_processed"`
}

type rawSnapshot struct {
	ID       string              `json:"id"`
	ShortID  string              `json:"short_id"`
	Time     time.Time           `json:"time"`
	Hostname string              `json:"hostname"`
	Username string              `json:"username"`
	Paths    []string            `json:"paths"`
	Tags     []string            `json:"tags"`
	Summary  *rawSnapshotSummary `json:"summary"`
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

type streamCaptureReader struct {
	r          io.Reader
	totalBytes int64
	preview    []byte
	maxPreview int
}

func newStreamCaptureReader(r io.Reader) *streamCaptureReader {
	return &streamCaptureReader{
		r:          r,
		maxPreview: streamPreviewCapBytes,
	}
}

func (s *streamCaptureReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.totalBytes += int64(n)
		if len(s.preview) < s.maxPreview {
			take := min(n, s.maxPreview-len(s.preview))
			s.preview = append(s.preview, p[:take]...)
		}
	}
	return n, err
}

func parseSnapshotsJSON(data []byte) ([]domain.SnapshotInfo, error) {
	return parseSnapshotsJSONStream(bytes.NewReader(data))
}

func parseSnapshotsJSONStream(r io.Reader) ([]domain.SnapshotInfo, error) {
	capReader := newStreamCaptureReader(r)
	br := bufio.NewReaderSize(capReader, 32*1024)
	skippedNoise, err := skipLeadingNonJSONLines(br)
	if err != nil {
		if errors.Is(err, io.EOF) {
			if skippedNoise {
				return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, io.ErrUnexpectedEOF)
			}
			return nil, nil
		}
		return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, err)
	}

	dec := json.NewDecoder(br)
	var out []domain.SnapshotInfo
	foundValue := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if foundValue {
				break
			}
			return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, err)
		}
		if tok == nil {
			foundValue = true
			continue
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			if foundValue {
				break
			}
			return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, fmt.Errorf("unexpected JSON token %v", tok))
		}
		switch delim {
		case '[':
			readAnyElem := false
			for dec.More() {
				snap, valid, err := decodeRawSnapshot(dec)
				if err != nil {
					if foundValue && !readAnyElem {
						return out, nil
					}
					return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, err)
				}
				readAnyElem = true
				if valid {
					out = append(out, snap.toDomain())
				}
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim(']') {
				if err == nil {
					err = fmt.Errorf("expected closing ], got %v", endTok)
				}
				return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, err)
			}
			foundValue = true
		case '{':
			snap, err := decodeRawSnapshotBody(dec)
			if err != nil {
				return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, err)
			}
			if snap.ID != "" || snap.ShortID != "" {
				out = append(out, snap.toDomain())
			}
			foundValue = true
		default:
			if foundValue {
				break
			}
			return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, fmt.Errorf("unexpected JSON delimiter %v", delim))
		}
	}
	if !foundValue && skippedNoise {
		return nil, wrapStreamJSONParseError("snapshots", capReader.totalBytes, capReader.preview, io.ErrUnexpectedEOF)
	}
	return out, nil
}

func parseForgetJSON(data []byte) (domain.ForgetResult, error) {
	return parseForgetJSONStream(bytes.NewReader(data))
}

func parseForgetJSONStream(r io.Reader) (domain.ForgetResult, error) {
	capReader := newStreamCaptureReader(r)
	br := bufio.NewReaderSize(capReader, 32*1024)
	skippedNoise, err := skipLeadingNonJSONLines(br)
	if err != nil {
		if errors.Is(err, io.EOF) {
			if skippedNoise {
				return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, io.ErrUnexpectedEOF)
			}
			return domain.ForgetResult{}, nil
		}
		return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, err)
	}

	dec := json.NewDecoder(br)
	var res domain.ForgetResult
	foundValue := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if foundValue {
				break
			}
			return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, err)
		}
		if tok == nil {
			foundValue = true
			continue
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			if foundValue {
				break
			}
			return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, fmt.Errorf("unexpected JSON token %v", tok))
		}
		switch delim {
		case '[':
			readAnyElem := false
			for dec.More() {
				if err := decodeForgetGroup(dec, &res); err != nil {
					if foundValue && !readAnyElem {
						return res, nil
					}
					return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, err)
				}
				readAnyElem = true
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim(']') {
				if err == nil {
					err = fmt.Errorf("expected closing ], got %v", endTok)
				}
				return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, err)
			}
			foundValue = true
		case '{':
			if err := decodeForgetGroupBody(dec, &res); err != nil {
				return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, err)
			}
			foundValue = true
		default:
			if foundValue {
				break
			}
			return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, fmt.Errorf("unexpected JSON delimiter %v", delim))
		}
	}
	if !foundValue && skippedNoise {
		return domain.ForgetResult{}, wrapStreamJSONParseError("forget", capReader.totalBytes, capReader.preview, io.ErrUnexpectedEOF)
	}
	return res, nil
}

func skipLeadingNonJSONLines(br *bufio.Reader) (bool, error) {
	skipped := false
	for {
		for {
			b, err := br.Peek(1)
			if err != nil {
				return skipped, err
			}
			if b[0] == ' ' || b[0] == '\t' || b[0] == '\r' || b[0] == '\n' {
				_, _ = br.ReadByte()
				continue
			}
			break
		}
		b, err := br.Peek(1)
		if err != nil {
			return skipped, err
		}
		switch b[0] {
		case '{':
			return skipped, nil
		case '[':
			if isLikelyJSONArrayStart(br) {
				return skipped, nil
			}
		case 'n':
			if isStandaloneJSONNull(br) {
				return skipped, nil
			}
		}
		skipped = true
		if _, err := br.ReadBytes('\n'); err != nil {
			return skipped, err
		}
	}
}

func isLikelyJSONArrayStart(br *bufio.Reader) bool {
	peeked, err := br.Peek(64)
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	for i := 1; i < len(peeked); i++ {
		c := peeked[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			continue
		}
		switch c {
		case '{', ']', '[', '"', 'n', 't', 'f', '-':
			return true
		default:
			return c >= '0' && c <= '9'
		}
	}
	return true
}

func isStandaloneJSONNull(br *bufio.Reader) bool {
	head, err := br.Peek(64)
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	if len(head) < 4 || !bytes.Equal(head[:4], []byte("null")) {
		return false
	}
	for i := 4; i < len(head); i++ {
		switch head[i] {
		case ' ', '\t':
			continue
		case '\r', '\n':
			return true
		default:
			return false
		}
	}
	return errors.Is(err, io.EOF)
}

func decodeForgetGroup(dec *json.Decoder, res *domain.ForgetResult) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	if tok != json.Delim('{') {
		return fmt.Errorf("expected forget group object, got %v", tok)
	}
	return decodeForgetGroupBody(dec, res)
}

func decodeForgetGroupBody(dec *json.Decoder, res *domain.ForgetResult) error {
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("expected object key, got %v", keyTok)
		}
		switch key {
		case "keep":
			snaps, err := decodeSnapshotArray(dec)
			if err != nil {
				return err
			}
			res.KeptSnapshots = append(res.KeptSnapshots, snaps...)
		case "remove":
			snaps, err := decodeSnapshotArray(dec)
			if err != nil {
				return err
			}
			res.RemovedSnapshots = append(res.RemovedSnapshots, snaps...)
		default:
			if err := skipJSONValue(dec); err != nil {
				return err
			}
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return err
	}
	if endTok != json.Delim('}') {
		return fmt.Errorf("expected closing }, got %v", endTok)
	}
	return nil
}

func decodeSnapshotArray(dec *json.Decoder) ([]domain.SnapshotInfo, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, nil
	}
	if tok != json.Delim('[') {
		return nil, fmt.Errorf("expected snapshot array, got %v", tok)
	}
	var out []domain.SnapshotInfo
	for dec.More() {
		snap, valid, err := decodeRawSnapshot(dec)
		if err != nil {
			return nil, err
		}
		if valid {
			out = append(out, snap.toDomain())
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if endTok != json.Delim(']') {
		return nil, fmt.Errorf("expected closing ], got %v", endTok)
	}
	return out, nil
}

func decodeRawSnapshot(dec *json.Decoder) (rawSnapshot, bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return rawSnapshot{}, false, err
	}
	if tok == nil {
		return rawSnapshot{}, false, nil
	}
	if tok != json.Delim('{') {
		return rawSnapshot{}, false, fmt.Errorf("expected snapshot object, got %v", tok)
	}
	snap, err := decodeRawSnapshotBody(dec)
	if err != nil {
		return rawSnapshot{}, false, err
	}
	return snap, true, nil
}

func decodeRawSnapshotBody(dec *json.Decoder) (rawSnapshot, error) {
	var snap rawSnapshot
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return rawSnapshot{}, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return rawSnapshot{}, fmt.Errorf("expected snapshot key, got %v", keyTok)
		}
		switch key {
		case "id":
			if err := dec.Decode(&snap.ID); err != nil {
				return rawSnapshot{}, err
			}
		case "short_id":
			if err := dec.Decode(&snap.ShortID); err != nil {
				return rawSnapshot{}, err
			}
		case "time":
			if err := dec.Decode(&snap.Time); err != nil {
				return rawSnapshot{}, err
			}
		case "hostname":
			if err := dec.Decode(&snap.Hostname); err != nil {
				return rawSnapshot{}, err
			}
		case "username":
			if err := dec.Decode(&snap.Username); err != nil {
				return rawSnapshot{}, err
			}
		case "tags":
			if err := dec.Decode(&snap.Tags); err != nil {
				return rawSnapshot{}, err
			}
		case "summary":
			if err := dec.Decode(&snap.Summary); err != nil {
				return rawSnapshot{}, err
			}
		case "paths":
			paths, err := decodeCappedStringArray(dec, maxSnapshotPaths)
			if err != nil {
				return rawSnapshot{}, err
			}
			snap.Paths = paths
		default:
			if err := skipJSONValue(dec); err != nil {
				return rawSnapshot{}, err
			}
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return rawSnapshot{}, err
	}
	if endTok != json.Delim('}') {
		return rawSnapshot{}, fmt.Errorf("expected closing }, got %v", endTok)
	}
	return snap, nil
}

func decodeCappedStringArray(dec *json.Decoder, limit int) ([]string, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, nil
	}
	if tok != json.Delim('[') {
		return nil, fmt.Errorf("expected string array, got %v", tok)
	}
	var out []string
	for dec.More() {
		var s string
		if err := dec.Decode(&s); err != nil {
			return nil, err
		}
		if len(out) < limit {
			out = append(out, s)
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if endTok != json.Delim(']') {
		return nil, fmt.Errorf("expected closing ], got %v", endTok)
	}
	return out, nil
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	if delim != '[' && delim != '{' {
		return fmt.Errorf("unexpected JSON delimiter %v", delim)
	}
	depth := 1
	for depth > 0 {
		next, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := next.(json.Delim); ok {
			switch d {
			case '[', '{':
				depth++
			case ']', '}':
				depth--
			}
		}
	}
	return nil
}

func wrapStreamJSONParseError(subcmd string, totalBytes int64, previewData []byte, err error) error {
	redacted := domain.RedactSecrets(strings.TrimSpace(string(previewData)))
	if strings.Contains(redacted, "-----BEGIN ") && strings.Contains(redacted, "PRIVATE KEY-----") {
		redacted = truncatedPEMRe.ReplaceAllString(redacted, "[REDACTED]")
	}
	preview := truncateUTF8Bytes(redacted, maxErrorPreviewBytes)
	detail := fmt.Sprintf("parse restic %s JSON (bytes=%d, preview=%q): %v", subcmd, totalBytes, preview, err)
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

func parseListFilesNDJSONStream(r io.Reader) ([]domain.FileEntry, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	var (
		entries []domain.FileEntry
		raw     rawListFileNode
	)
	for {
		line, err := br.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			if entry, isNode, fastOK := fastParseListFileLine(trimmed); fastOK {
				if isNode {
					entries = append(entries, entry)
				}
			} else {
				raw = rawListFileNode{}
				if uErr := json.Unmarshal(trimmed, &raw); uErr == nil && (raw.StructType == "node" || raw.MessageType == "node") {
					entries = append(entries, domain.FileEntry{
						Name: raw.Name, Type: raw.Type, Path: raw.Path, Size: raw.Size, MTime: raw.MTime, Mode: raw.Mode,
					})
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return entries, nil
			}
			return entries, err
		}
	}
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
	year := d[0]*100 + d[1]
	t := time.Date(year, time.Month(d[2]), d[3], d[4], d[5], d[6], 0, time.UTC)
	if t.Year() != year || int(t.Month()) != d[2] || t.Day() != d[3] {
		return time.Time{}, false
	}
	return t, true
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
