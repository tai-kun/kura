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

func requireRealRcloneAndFreeOAuthPort(t *testing.T) string {
	t.Helper()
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
	return rcloneBin
}

type localOAuth2Capture struct {
	mu             sync.Mutex
	gotAuthQuery   url.Values
	gotTokenForm   url.Values
	gotBasicClient string
	gotBasicSecret string
	server         *httptest.Server
}

func startLocalOAuth2Server(t *testing.T, accessToken, refreshToken string) *localOAuth2Capture {
	t.Helper()
	cap := &localOAuth2Capture{}
	cap.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth":
			q := r.URL.Query()
			cap.mu.Lock()
			cap.gotAuthQuery = q
			cap.mu.Unlock()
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
			cap.mu.Lock()
			cap.gotTokenForm = r.PostForm
			cap.gotBasicClient = u
			cap.gotBasicSecret = p
			cap.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  accessToken,
				"token_type":    "Bearer",
				"refresh_token": refreshToken,
				"expires_in":    3600,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(cap.server.Close)
	return cap
}

func installFakeXdgOpen(t *testing.T, dir, urlFile string, spawnHoldingChild bool) {
	t.Helper()
	fakeBinDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBinDir, 0o700); err != nil {
		t.Fatalf("mkdir fakeBinDir: %v", err)
	}
	script := "#!/bin/sh\n"
	if spawnHoldingChild {
		// Simulate a newly launched browser process that keeps inherited stdout/stderr pipes open.
		script += "sleep 10 &\n"
	}
	script += "printf '%s' \"$1\" > \"" + urlFile + "\"\n"
	for _, opener := range []string{"xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(fakeBinDir, opener), []byte(script), 0o700); err != nil {
			t.Fatalf("write fake %s: %v", opener, err)
		}
	}
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestStartGDriveOAuth_RealRcloneLocalOAuth2Server(t *testing.T) {
	rcloneBin := requireRealRcloneAndFreeOAuthPort(t)

	// Arrange
	oauth := startLocalOAuth2Server(t, "real-rclone-access-token", "real-rclone-refresh-token")
	dir := t.TempDir()
	urlFile := filepath.Join(dir, "opened-url.txt")
	installFakeXdgOpen(t, dir, urlFile, false)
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
			oauth.server.URL+"/auth",
			oauth.server.URL+"/token",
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
			oauth.server.URL+"/auth",
			oauth.server.URL+"/token",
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

	if err := WriteGDriveRemote(cfgPath, "kura-gdrive", res.token, "test-client-id", "test-client-secret"); err != nil {
		t.Fatalf("WriteGDriveRemote: %v", err)
	}
	remotes, err := ListGDriveRemotes(cfgPath)
	if err != nil || len(remotes) != 1 || remotes[0] != "kura-gdrive" {
		t.Fatalf("ListGDriveRemotes after real OAuth: remotes=%v err=%v", remotes, err)
	}

	oauth.mu.Lock()
	defer oauth.mu.Unlock()
	if oauth.gotAuthQuery.Get("client_id") != "test-client-id" {
		t.Fatalf("expected client_id=test-client-id, got %q", oauth.gotAuthQuery.Get("client_id"))
	}
	if oauth.gotAuthQuery.Get("scope") != "https://www.googleapis.com/auth/drive.file" {
		t.Fatalf("expected drive.file scope, got %q", oauth.gotAuthQuery.Get("scope"))
	}
	if oauth.gotAuthQuery.Get("redirect_uri") != "http://127.0.0.1:53682/" {
		t.Fatalf("expected loopback redirect_uri, got %q", oauth.gotAuthQuery.Get("redirect_uri"))
	}
	if oauth.gotTokenForm.Get("code") != "integration-auth-code-123" {
		t.Fatalf("expected exchanged code, got %q", oauth.gotTokenForm.Get("code"))
	}
	clientIDInToken := oauth.gotTokenForm.Get("client_id")
	if clientIDInToken == "" {
		clientIDInToken = oauth.gotBasicClient
	}
	clientSecretInToken := oauth.gotTokenForm.Get("client_secret")
	if clientSecretInToken == "" {
		clientSecretInToken = oauth.gotBasicSecret
	}
	if clientIDInToken != "test-client-id" || clientSecretInToken != "test-client-secret" {
		t.Fatalf("unexpected token client credentials: id=%q secret=%q", clientIDInToken, clientSecretInToken)
	}
}

func TestStartGDriveOAuth_RealRcloneSucceedsWhenBrowserChildHoldsStdoutOpen(t *testing.T) {
	rcloneBin := requireRealRcloneAndFreeOAuthPort(t)

	// Arrange
	oauth := startLocalOAuth2Server(t, "tok-after-waitdelay", "ref-after-waitdelay")
	dir := t.TempDir()
	urlFile := filepath.Join(dir, "opened-url.txt")
	installFakeXdgOpen(t, dir, urlFile, true)

	// Act
	type oauthResult struct {
		token string
		err   error
	}
	resCh := make(chan oauthResult, 1)
	go func() {
		tok, runErr := startGDriveOAuthWithEndpoints(
			context.Background(),
			rcloneBin,
			filepath.Join(dir, "rclone.conf"),
			"cid-waitdelay",
			"csec-waitdelay",
			oauth.server.URL+"/auth",
			oauth.server.URL+"/token",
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
		t.Fatalf("real rclone authorize failed when browser child held stdout open: %v", res.err)
	}
	var parsedToken struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(res.token), &parsedToken); err != nil {
		t.Fatalf("unmarshal extracted token %q: %v", res.token, err)
	}
	if parsedToken.AccessToken != "tok-after-waitdelay" {
		t.Fatalf("unexpected access token: %q", parsedToken.AccessToken)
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
