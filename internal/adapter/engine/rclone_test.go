package engine

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestBuildGDriveAuthorizeBlob(t *testing.T) {
	// Arrange & Act
	defaultBlob, err := buildGDriveAuthorizeBlob("", "")
	if err != nil {
		t.Fatalf("buildGDriveAuthorizeBlob default: %v", err)
	}
	customBlob, err := buildGDriveAuthorizeBlob("  cid-123  ", "  csec-456  ")
	if err != nil {
		t.Fatalf("buildGDriveAuthorizeBlob custom: %v", err)
	}

	// Assert
	defaultRaw, err := base64.RawStdEncoding.DecodeString(defaultBlob)
	if err != nil {
		t.Fatalf("decode default blob: %v", err)
	}
	if string(defaultRaw) != `{"scope":"drive.file"}` {
		t.Fatalf("unexpected default blob JSON: %s", defaultRaw)
	}

	customRaw, err := base64.RawStdEncoding.DecodeString(customBlob)
	if err != nil {
		t.Fatalf("decode custom blob: %v", err)
	}
	var parsed gdriveAuthorizeConfig
	if err := json.Unmarshal(customRaw, &parsed); err != nil {
		t.Fatalf("unmarshal custom blob: %v", err)
	}
	if parsed.Scope != "drive.file" || parsed.ClientID != "cid-123" || parsed.ClientSecret != "csec-456" {
		t.Fatalf("unexpected custom blob config: %+v", parsed)
	}
}
