package usecase

import (
	"strings"
	"testing"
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
