package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestStartGDriveOAuth_PassesBase64BlobAndExtractsToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake rclone test runs on Unix")
	}

	// Arrange
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	fakeRclone := filepath.Join(dir, "fake-rclone.sh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + argsFile + "\"\nprintf -- 'Paste the following:\\n--->\\n{\"access_token\":\"tok-ok\"}\\n<---End paste\\n'\n"
	if err := os.WriteFile(fakeRclone, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake rclone: %v", err)
	}
	cfgPath := filepath.Join(dir, "rclone.conf")

	// Act
	token, err := StartGDriveOAuth(context.Background(), fakeRclone, cfgPath, "my-cid", "my-csec")

	// Assert
	if err != nil {
		t.Fatalf("StartGDriveOAuth: %v", err)
	}
	if token != `{"access_token":"tok-ok"}` {
		t.Fatalf("unexpected token: %q", token)
	}
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	expectedBlob, _ := buildGDriveAuthorizeBlob("my-cid", "my-csec")
	if len(lines) != 4 || lines[0] != "authorize" || lines[1] != "--" || lines[2] != "drive" || lines[3] != expectedBlob {
		t.Fatalf("unexpected rclone args: %v", lines)
	}
}

func TestStartGDriveOAuth_SucceedsWhenBrowserChildHoldsStdoutOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake rclone test runs on Unix")
	}

	// Arrange
	dir := t.TempDir()
	fakeRclone := filepath.Join(dir, "fake-rclone-child.sh")
	script := "#!/bin/sh\nsleep 10 &\nprintf -- '--->\\n{\"access_token\":\"tok-waitdelay\"}\\n<---\\n'\nexit 0\n"
	if err := os.WriteFile(fakeRclone, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake rclone: %v", err)
	}

	// Act
	token, err := StartGDriveOAuth(context.Background(), fakeRclone, filepath.Join(dir, "rclone.conf"), "", "")

	// Assert
	if err != nil {
		t.Fatalf("expected OAuth to succeed despite WaitDelay, got: %v", err)
	}
	if token != `{"access_token":"tok-waitdelay"}` {
		t.Fatalf("unexpected token: %q", token)
	}
}
