//declscope:namespace rclone

package engine

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStartGDriveOAuth_RealRcloneLocalOAuth2Server(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake xdg-open browser helper runs on Unix")
	}
	rcloneBin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone binary not found in PATH")
	}
	if probe, err := net.Listen("tcp", "127.0.0.1:53682"); err != nil {
		t.Skipf("port 127.0.0.1:53682 already in use: %v", err)
	} else {
		_ = probe.Close()
	}

	// Arrange
	var (
		mu             sync.Mutex
		gotAuthQuery   url.Values
		gotTokenForm   url.Values
		gotBasicClient string
		gotBasicSecret string
	)
	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth":
			q := r.URL.Query()
			mu.Lock()
			gotAuthQuery = q
			mu.Unlock()
			redir, parseErr := url.Parse(q.Get("redirect_uri"))
			if parseErr != nil {
				http.Error(w, "bad redirect_uri", http.StatusBadRequest)
				return
			}
			rq := redir.Query()
			rq.Set("code", "integration-auth-code-123")
			rq.Set("state", q.Get("state"))
			redir.RawQuery = rq.Encode()
			http.Redirect(w, r, redir.String(), http.StatusFound)
		case "/token":
			_ = r.ParseForm()
			u, p, _ := r.BasicAuth()
			mu.Lock()
			gotTokenForm = r.PostForm
			gotBasicClient = u
			gotBasicSecret = p
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "real-rclone-access-token",
				"token_type":    "Bearer",
				"refresh_token": "real-rclone-refresh-token",
				"expires_in":    3600,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer oauthSrv.Close()

	dir := t.TempDir()
	urlFile := filepath.Join(dir, "opened-url.txt")
	fakeBinDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBinDir, 0o700); err != nil {
		t.Fatalf("mkdir fakeBinDir: %v", err)
	}
	fakeXdgOpen := filepath.Join(fakeBinDir, "xdg-open")
	xdgScript := "#!/bin/sh\nprintf '%s' \"$1\" > \"" + urlFile + "\"\n"
	if err := os.WriteFile(fakeXdgOpen, []byte(xdgScript), 0o700); err != nil {
		t.Fatalf("write fake xdg-open: %v", err)
	}
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cfgPath := filepath.Join(dir, "rclone.conf")

	// Act 1: start a first real rclone authorize, let it bind 127.0.0.1:53682, then cancel it.
	cancelCtx, cancelFirst := context.WithCancel(context.Background())
	firstErrCh := make(chan error, 1)
	go func() {
		_, firstErr := startGDriveOAuthWithEndpoints(
			cancelCtx,
			rcloneBin,
			cfgPath,
			"test-client-id",
			"test-client-secret",
			oauthSrv.URL+"/auth",
			oauthSrv.URL+"/token",
		)
		firstErrCh <- firstErr
	}()

	waitForFile(t, urlFile, 5*time.Second)
	cancelFirst()
	if firstErr := <-firstErrCh; firstErr == nil {
		t.Fatal("expected canceled first real rclone authorize to return error")
	}
	_ = os.Remove(urlFile)

	// Act 2: immediately run a second real rclone authorize and complete the full OAuth2 loopback flow.
	type oauthResult struct {
		token string
		err   error
	}
	resCh := make(chan oauthResult, 1)
	go func() {
		tok, runErr := startGDriveOAuthWithEndpoints(
			context.Background(),
			rcloneBin,
			cfgPath,
			"test-client-id",
			"test-client-secret",
			oauthSrv.URL+"/auth",
			oauthSrv.URL+"/token",
		)
		resCh <- oauthResult{token: tok, err: runErr}
	}()

	authLink := waitForFile(t, urlFile, 5*time.Second)
	resp, err := http.Get(authLink) //nolint:gosec // loopback test URL captured from local rclone authorize
	if err != nil {
		t.Fatalf("GET rclone loopback auth URL %q: %v", authLink, err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	res := <-resCh

	// Assert
	if res.err != nil {
		t.Fatalf("second real rclone authorize failed: %v", res.err)
	}
	var parsedToken struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal([]byte(res.token), &parsedToken); err != nil {
		t.Fatalf("unmarshal extracted token %q: %v", res.token, err)
	}
	if parsedToken.AccessToken != "real-rclone-access-token" || parsedToken.RefreshToken != "real-rclone-refresh-token" {
		t.Fatalf("unexpected token payload: %+v", parsedToken)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotAuthQuery.Get("client_id") != "test-client-id" {
		t.Fatalf("expected client_id=test-client-id, got %q", gotAuthQuery.Get("client_id"))
	}
	if gotAuthQuery.Get("scope") != "https://www.googleapis.com/auth/drive.file" {
		t.Fatalf("expected drive.file scope, got %q", gotAuthQuery.Get("scope"))
	}
	if gotAuthQuery.Get("redirect_uri") != "http://127.0.0.1:53682/" {
		t.Fatalf("expected loopback redirect_uri, got %q", gotAuthQuery.Get("redirect_uri"))
	}
	if gotTokenForm.Get("code") != "integration-auth-code-123" {
		t.Fatalf("expected exchanged code, got %q", gotTokenForm.Get("code"))
	}
	clientIDInToken := gotTokenForm.Get("client_id")
	if clientIDInToken == "" {
		clientIDInToken = gotBasicClient
	}
	clientSecretInToken := gotTokenForm.Get("client_secret")
	if clientSecretInToken == "" {
		clientSecretInToken = gotBasicSecret
	}
	if clientIDInToken != "test-client-id" || clientSecretInToken != "test-client-secret" {
		t.Fatalf("unexpected token client credentials: id=%q secret=%q", clientIDInToken, clientSecretInToken)
	}
}

func waitForFile(t *testing.T, path string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(path) //nolint:gosec // temp file created in test directory
		if err == nil {
			val := strings.TrimSpace(string(raw))
			if val != "" {
				return val
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for non-empty file %s", path)
	return ""
}
