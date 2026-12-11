//declscope:namespace diagnostics

package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestRedactDiagnosticTextMasksJSONAndKeyValueSecrets(t *testing.T) {
	// Arrange
	raw := `{"access_token": "ya29.super-secret-token", "password": "my-secret-password", "refresh_token":"1//abc"} Bearer eyJhbGciOi.payload.sig`

	// Act
	out := RedactDiagnosticText(raw, false, "", "")

	// Assert
	for _, leaked := range []string{"ya29.super-secret-token", "my-secret-password", "1//abc", "eyJhbGciOi"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("expected secret %q to be redacted, got: %s", leaked, out)
		}
	}
}

func TestRedactDiagnosticText_DoubleEscapedJSONAndExtendedSecrets(t *testing.T) {
	// Arrange
	dummyPAT := "ghp_" + strings.Repeat("1a2b3c4d5e", 3)
	raw := strings.Join([]string{
		`{\"access_token\":\"ya29.doubleEscapedToken123\",\"client_secret\":\"super-sec\"}`,
		`https://alice:hunter2@backup.example.com/repo`,
		"Authorization: Basic dXNlcjpwYXNzMTIz",
		"Cookie: session=abc123secret",
		"Set-Cookie: sid=setcookie999",
		"X-API-Key: my-api-key-999",
		"X-Auth-Token: my-auth-token-888",
		"status: clean line starting with s",
		"config: clean line starting with c",
		"xdg: clean line starting with x",
		"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcw\n-----END PRIVATE KEY-----",
		dummyPAT,
		"AKIAIOSFODNN7EXAMPLE",
		`C:\\Users\\alice\\Documents`,
	}, "\n")

	// Act
	out := RedactDiagnosticText(raw, true, `C:\Users\alice`, "alice")

	// Assert
	for _, leaked := range []string{
		"ya29.doubleEscapedToken123",
		"super-sec",
		"hunter2",
		"dXNlcjpwYXNzMTIz",
		"abc123secret",
		"setcookie999",
		"my-api-key-999",
		"my-auth-token-888",
		"MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcw",
		dummyPAT,
		"AKIAIOSFODNN7EXAMPLE",
		`C:\\Users\\alice`,
	} {
		if strings.Contains(out, leaked) {
			t.Fatalf("expected %q to be redacted/anonymized, got:\n%s", leaked, out)
		}
	}
	for _, preserved := range []string{
		"status: clean line starting with s",
		"config: clean line starting with c",
		"xdg: clean line starting with x",
	} {
		if !strings.Contains(out, preserved) {
			t.Fatalf("expected non-sensitive line %q to be preserved, got:\n%s", preserved, out)
		}
	}
}

type stubDiagConfigStore struct {
	cfg  domain.AppConfig
	path string
}

func (s stubDiagConfigStore) Load(context.Context) (domain.AppConfig, error) { return s.cfg, nil }
func (s stubDiagConfigStore) Save(context.Context, domain.AppConfig) error   { return nil }
func (s stubDiagConfigStore) ConfigPath() string                             { return s.path }

type stubDiagEnvChecker struct {
	health domain.EnvHealth
}

func (s stubDiagEnvChecker) Check(context.Context, domain.AppConfig, string) domain.EnvHealth {
	return s.health
}

func TestExportDiagnosticZIP_ValidJSONAndSensitiveKeysRedacted(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	missingCfgPath := filepath.Join(dir, "nonexistent-config.toml")
	outZip := filepath.Join(dir, "diag.zip")

	cfg := domain.AppConfig{
		Version: domain.CurrentConfigVersion,
		Profiles: []domain.Profile{
			{
				ID:   "p1",
				Name: "Main",
				Targets: []domain.TargetConfig{
					{
						ID:   "t1",
						Type: "gdrive",
						Options: map[string]any{
							"client_secret": "testsec1111",
							"note":          `password="dummy-inline-pass-456"`,
						},
					},
				},
			},
		},
	}
	health := domain.EnvHealth{
		Healthy:       true,
		SchedulerNote: `token="testtok2222"`,
	}
	uc := NewDiagnosticsUseCase(
		stubDiagConfigStore{cfg: cfg, path: missingCfgPath},
		nil,
		stubDiagEnvChecker{health: health},
		"",
		"1.0.0",
	)

	// Act
	if err := uc.ExportDiagnosticZIP(context.Background(), outZip, false); err != nil {
		t.Fatalf("ExportDiagnosticZIP: %v", err)
	}

	// Assert
	zr, err := zip.OpenReader(outZip)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer func() { _ = zr.Close() }()

	seen := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		seen[f.Name] = string(data)
	}

	for _, name := range []string{"env_health.json", "config.json"} {
		content, ok := seen[name]
		if !ok {
			t.Fatalf("expected %s in diagnostic ZIP", name)
		}
		if !json.Valid([]byte(content)) {
			t.Fatalf("%s is not valid JSON:\n%s", name, content)
		}
		for _, leaked := range []string{"testsec1111", "dummy-inline-pass-456", "testtok2222"} {
			if strings.Contains(content, leaked) {
				t.Fatalf("expected %q redacted in %s:\n%s", leaked, name, content)
			}
		}
	}
}

func TestWriteLogsToZipWithLimits_KeepsLatestTailAndPrependsTruncatedMarker(t *testing.T) {
	// Arrange
	logsDir := t.TempDir()
	var lines []string
	for i := range 60 {
		lines = append(lines, domain.FormatJSONLogEntry(domain.JSONLogEntry{
			Level:  domain.LogLevelInfo,
			Source: domain.LogSourceKura,
			Event:  "tick",
			Msg:    fmt.Sprintf("log-entry-%03d secret=dummy-log-sec-%03d", i, i),
		}))
	}
	logPath := filepath.Join(logsDir, "kura.jsonl")
	if err := os.WriteFile(logPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write kura.jsonl: %v", err)
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)

	// Act
	if err := writeLogsToZipWithLimits(zw, logsDir, domain.RedactSecrets, 1024, 4096); err != nil {
		t.Fatalf("writeLogsToZipWithLimits: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	// Assert
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if len(zr.File) != 1 {
		t.Fatalf("expected 1 file in zip, got %d", len(zr.File))
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatalf("open zip entry: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()

	content := string(data)
	if !domain.IsValidJSONL(content) {
		t.Fatalf("expected valid JSONL in zipped log, got:\n%s", content)
	}
	if strings.Contains(content, "dummy-log-sec-") {
		t.Fatalf("expected secrets redacted in zipped log")
	}
	zipLines := strings.Split(strings.TrimSpace(content), "\n")
	if len(zipLines) < 2 {
		t.Fatalf("expected marker + tail lines, got %d", len(zipLines))
	}
	var first domain.JSONLogEntry
	if err := json.Unmarshal([]byte(zipLines[0]), &first); err != nil {
		t.Fatalf("unmarshal first line: %v", err)
	}
	if first.Event != "log_truncated" {
		t.Fatalf("expected first line to be log_truncated, got %+v", first)
	}
	if !strings.Contains(zipLines[len(zipLines)-1], "log-entry-059") {
		t.Fatalf("expected latest entry log-entry-059 preserved at tail, got %q", zipLines[len(zipLines)-1])
	}
	if strings.Contains(content, "log-entry-000") {
		t.Fatalf("expected oldest entry log-entry-000 omitted from tail-truncated log")
	}
}
