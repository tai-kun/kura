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
