package domain

import (
	"strings"
	"testing"
)

func TestRedactSecrets_MasksOAuthRcloneAndCommonCredentials(t *testing.T) {
	// Arrange
	raw := strings.Join([]string{
		`token = {"access_token":"ya29.a0AfH6SMBxSecretToken","token_type":"Bearer","refresh_token":"1//0gSecretRefreshToken","expiry":"2026-12-07T00:00:00Z"}`,
		`client_secret = GOCSPX-topSecretClient123`,
		`https://oauth2.googleapis.com/token?client_secret=querySecret999&grant_type=refresh_token`,
		`Bearer ya29.standaloneAccessToken`,
		`refresh failed for 1//04standaloneRefreshToken`,
		`https://alice:hunter2@backup.example.com/repo`,
		"-----BEGIN " + "PRIVATE KEY-----\n" + "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcw\n" + "-----END " + "PRIVATE KEY-----",
		`clean line: backup completed successfully`,
	}, "\n")

	// Act
	out := RedactSecrets(raw)

	// Assert
	for _, leaked := range []string{
		"ya29.a0AfH6SMBxSecretToken",
		"1//0gSecretRefreshToken",
		"GOCSPX-topSecretClient123",
		"querySecret999",
		"ya29.standaloneAccessToken",
		"1//04standaloneRefreshToken",
		"hunter2",
		"MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcw",
	} {
		if strings.Contains(out, leaked) {
			t.Fatalf("expected secret %q to be redacted, got:\n%s", leaked, out)
		}
	}
	if !strings.Contains(out, "clean line: backup completed successfully") {
		t.Fatalf("expected non-sensitive line to be preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in output, got:\n%s", out)
	}
}

func TestRedactErrorParams_RedactsStringsWithoutMutatingInput(t *testing.T) {
	// Arrange
	orig := map[string]any{
		"detail": "upload failed: client_secret=secret-val-1 token=ya29.abc123",
		"count":  3,
		"nested": map[string]any{"hint": "1//refresh-secret"},
	}

	// Act
	redacted := RedactErrorParams(orig)

	// Assert
	detail, _ := redacted["detail"].(string)
	if strings.Contains(detail, "secret-val-1") || strings.Contains(detail, "ya29.abc123") {
		t.Fatalf("expected detail param redacted, got %q", detail)
	}
	if orig["detail"] != "upload failed: client_secret=secret-val-1 token=ya29.abc123" {
		t.Fatalf("expected original params map not to be mutated")
	}
	nested, _ := redacted["nested"].(map[string]any)
	if hint, _ := nested["hint"].(string); strings.Contains(hint, "refresh-secret") {
		t.Fatalf("expected nested map value redacted, got %q", hint)
	}
	if redacted["count"] != 3 {
		t.Fatalf("expected non-string value preserved, got %v", redacted["count"])
	}
}

func TestRedactErrorParams_HandlesAnySlicesAndSensitiveKeys(t *testing.T) {
	// Arrange
	orig := map[string]any{
		"password": "dummy-password-val-123",
		"items": []any{
			"client_secret=testsec2222",
			map[string]any{"refresh_token": "dummy-refresh-789"},
		},
	}

	// Act
	redacted := RedactErrorParams(orig)

	// Assert
	if redacted["password"] != "[REDACTED]" {
		t.Fatalf("expected password key redacted, got %v", redacted["password"])
	}
	items, ok := redacted["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("expected []any preserved, got %T %v", redacted["items"], redacted["items"])
	}
	if s, _ := items[0].(string); strings.Contains(s, "testsec2222") {
		t.Fatalf("expected []any string element redacted, got %q", s)
	}
	nested, _ := items[1].(map[string]any)
	if nested["refresh_token"] != "[REDACTED]" {
		t.Fatalf("expected nested refresh_token redacted, got %v", nested["refresh_token"])
	}
}
