package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	rcloneVerRe      = regexp.MustCompile(`(?m)^rclone\s+(v[^\s]+)`)
	rcloneGoVerRe    = regexp.MustCompile(`(?m)^-?\s*go/version:\s*go(\d+)\.(\d+)(\.\d+)?`)
	rcloneRemoteName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
)

// ParseRcloneVersion extracts rclone version, Go toolchain version, and PQ-TLS readiness (Go 1.24+).
func ParseRcloneVersion(output, godebug string) (rcloneVer, goVer string, pqTLSReady bool) {
	if m := rcloneVerRe.FindStringSubmatch(output); len(m) >= 2 {
		rcloneVer = m[1]
	}
	m := rcloneGoVerRe.FindStringSubmatch(output)
	if len(m) < 3 {
		return rcloneVer, "", false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	goVer = fmt.Sprintf("go%s.%s%s", m[1], m[2], m[3])

	settings := parseGoDebugLastWins(godebug)
	if settings["tls13"] == "0" || settings["tlsmlkem"] == "0" || settings["tlssecpmlkem"] == "0" {
		return rcloneVer, goVer, false
	}
	pqTLSReady = major > 1 || (major == 1 && minor >= 24)
	return rcloneVer, goVer, pqTLSReady
}

func parseGoDebugLastWins(godebug string) map[string]string {
	out := make(map[string]string)
	for _, entry := range strings.Split(godebug, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// WriteGDriveRemote safely writes or updates a Google Drive remote in the isolated 0600 rclone.conf.
func WriteGDriveRemote(configPath, remoteName, tokenJSON, clientID, clientSecret string) error {
	if !rcloneRemoteName.MatchString(remoteName) {
		return fmt.Errorf("invalid rclone remote name")
	}
	if hasControlChars(clientID) || hasControlChars(clientSecret) || hasControlChars(tokenJSON) {
		return fmt.Errorf("invalid control characters in rclone remote configuration")
	}
	trimmedToken := strings.TrimSpace(tokenJSON)
	if trimmedToken != "" && !json.Valid([]byte(trimmedToken)) {
		return fmt.Errorf("invalid OAuth token JSON")
	}
	if info, err := os.Lstat(configPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to overwrite symlink rclone config")
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		return err
	}

	existing := ""
	raw, err := os.ReadFile(configPath) //nolint:gosec // app-isolated rclone.conf after symlink check
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		existing = string(raw)
	}

	var kept []string
	inTarget := false
	header := "[" + remoteName + "]"
	if existing != "" {
		for _, line := range strings.Split(strings.TrimSuffix(existing, "\n"), "\n") {
			line = strings.TrimSuffix(line, "\r")
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
				inTarget = trimmed == header
			}
			if !inTarget {
				kept = append(kept, line)
			}
		}
	}

	var b strings.Builder
	for _, line := range kept {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n\n") {
		b.WriteByte('\n')
	}

	b.WriteString(header + "\n")
	b.WriteString("type = drive\n")
	b.WriteString("scope = drive.file\n")
	if strings.TrimSpace(clientID) != "" {
		b.WriteString("client_id = " + strings.TrimSpace(clientID) + "\n")
	}
	if strings.TrimSpace(clientSecret) != "" {
		b.WriteString("client_secret = " + strings.TrimSpace(clientSecret) + "\n")
	}
	if trimmedToken != "" {
		b.WriteString("token = " + trimmedToken + "\n")
	}

	tmp, err := os.CreateTemp(filepath.Dir(configPath), ".rclone-*.conf.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(b.String()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, configPath); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(configPath)); err == nil { //nolint:gosec // parent directory of app-isolated rclone.conf for fsync
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

const (
	defaultGDriveOAuthTimeout = 5 * time.Minute
	gdriveOAuthWaitDelay      = 3 * time.Second
)

var browserLaunchEnvKeys = []string{
	"DISPLAY",
	"XAUTHORITY",
	"WAYLAND_DISPLAY",
	"DBUS_SESSION_BUS_ADDRESS",
	"XDG_CURRENT_DESKTOP",
	"XDG_SESSION_TYPE",
	"BROWSER",
}

type gdriveAuthorizeConfig struct {
	Scope        string `json:"scope"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	AuthURL      string `json:"auth_url,omitempty"`
	TokenURL     string `json:"token_url,omitempty"`
}

func buildGDriveAuthorizeBlob(clientID, clientSecret string) (string, error) {
	return buildGDriveAuthorizeBlobWithEndpoints(clientID, clientSecret, "", "")
}

func buildGDriveAuthorizeBlobWithEndpoints(clientID, clientSecret, authURL, tokenURL string) (string, error) {
	raw, err := json.Marshal(gdriveAuthorizeConfig{
		Scope:        "drive.file",
		ClientID:     strings.TrimSpace(clientID),
		ClientSecret: strings.TrimSpace(clientSecret),
		AuthURL:      strings.TrimSpace(authURL),
		TokenURL:     strings.TrimSpace(tokenURL),
	})
	if err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(raw), nil
}

// StartGDriveOAuth invokes `rclone authorize drive <base64_blob>` with isolated config and returns the OAuth token JSON.
func StartGDriveOAuth(ctx context.Context, rclonePath, configPath, clientID, clientSecret string) (string, error) {
	return startGDriveOAuthWithEndpoints(ctx, rclonePath, configPath, clientID, clientSecret, "", "")
}

func startGDriveOAuthWithEndpoints(ctx context.Context, rclonePath, configPath, clientID, clientSecret, authURL, tokenURL string) (string, error) {
	if strings.TrimSpace(rclonePath) == "" {
		rclonePath = "rclone"
	}
	if hasControlChars(clientID) || hasControlChars(clientSecret) {
		return "", fmt.Errorf("invalid control characters in OAuth client credentials")
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultGDriveOAuthTimeout)
		defer cancel()
	}
	blob, err := buildGDriveAuthorizeBlobWithEndpoints(clientID, clientSecret, authURL, tokenURL)
	if err != nil {
		return "", fmt.Errorf("encode rclone authorize config: %w", err)
	}
	cmd := exec.CommandContext(ctx, rclonePath, "authorize", "--", "drive", blob) //nolint:gosec // rclonePath is configured binary and blob is base64-encoded JSON
	// Avoid blocking on browser child processes that inherit stdout/stderr descriptors.
	cmd.WaitDelay = gdriveOAuthWaitDelay
	envMap := buildSanitizedParentEnvMap()
	for _, key := range browserLaunchEnvKeys {
		if val, ok := os.LookupEnv(key); ok && val != "" {
			setEnvKey(envMap, key, val)
		}
	}
	setEnvKey(envMap, "LC_ALL", "C")
	setEnvKey(envMap, "LANG", "C")
	setEnvKey(envMap, "RCLONE_CONFIG", configPath)
	env := make([]string, 0, len(envMap))
	for k, v := range envMap {
		env = append(env, k+"="+v)
	}
	cmd.Env = env

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		// When a spawned browser child keeps stdout/stderr open after rclone exits 0,
		// os/exec returns exec.ErrWaitDelay even though the token was already written.
		completedWithInheritedIO := errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil && cmd.ProcessState != nil && cmd.ProcessState.Success()
		if !completedWithInheritedIO {
			return "", classifyRcloneError(ctx.Err(), err, stderrBuf.String())
		}
	}
	token := extractRcloneToken(stdoutBuf.String())
	if token == "" {
		return "", fmt.Errorf("failed to extract OAuth token from rclone authorize output")
	}
	if !json.Valid([]byte(token)) {
		return "", fmt.Errorf("extracted OAuth token is not valid JSON")
	}
	return token, nil
}

func extractRcloneToken(output string) string {
	start := strings.Index(output, "--->")
	if start < 0 {
		return ""
	}
	rest := output[start+len("--->"):]
	end := strings.Index(rest, "<---")
	if end < 0 {
		return ""
	}
	raw := strings.TrimSpace(rest[:end])
	if raw == "" {
		return ""
	}
	if json.Valid([]byte(raw)) {
		return raw
	}
	// `rclone authorize <backend> <base64_blob>` outputs a base64-encoded JSON envelope `{"token":"..."}`.
	decoded, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		decoded, err = base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return raw
		}
	}
	var envelope struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(decoded, &envelope); err == nil && strings.TrimSpace(envelope.Token) != "" {
		return strings.TrimSpace(envelope.Token)
	}
	if json.Valid(decoded) {
		return strings.TrimSpace(string(decoded))
	}
	return raw
}

// ListGDriveRemotes returns sorted remote names configured as Google Drive with an OAuth token in configPath.
func ListGDriveRemotes(configPath string) ([]string, error) {
	if strings.TrimSpace(configPath) == "" {
		return []string{}, nil
	}
	info, err := os.Lstat(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to read symlink rclone config")
	}
	raw, err := os.ReadFile(configPath) //nolint:gosec // app-isolated rclone.conf after symlink check
	if err != nil {
		return nil, err
	}
	var (
		current  string
		isDrive  bool
		hasToken bool
		remotes  []string
	)
	flush := func() {
		if current != "" && isDrive && hasToken {
			remotes = append(remotes, current)
		}
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			flush()
			current = strings.TrimSpace(line[1 : len(line)-1])
			isDrive = false
			hasToken = false
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		switch key {
		case "type":
			isDrive = strings.EqualFold(val, "drive")
		case "token":
			hasToken = val != ""
		}
	}
	flush()
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if remotes == nil {
		return []string{}, nil
	}
	slices.Sort(remotes)
	return slices.Compact(remotes), nil
}

// HasGDriveCustomClientID reports whether remoteName in configPath is a Google Drive remote with a non-empty custom client_id.
func HasGDriveCustomClientID(configPath, remoteName string) bool {
	if strings.TrimSpace(configPath) == "" || strings.TrimSpace(remoteName) == "" {
		return false
	}
	info, err := os.Lstat(configPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	raw, err := os.ReadFile(configPath) //nolint:gosec // app-isolated rclone.conf after symlink check
	if err != nil {
		return false
	}
	inTarget := false
	isDrive := false
	hasClientID := false
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			if inTarget {
				break
			}
			section := strings.TrimSpace(line[1 : len(line)-1])
			inTarget = section == remoteName
			continue
		}
		if !inTarget {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		val := strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "type":
			isDrive = strings.EqualFold(val, "drive")
		case "client_id":
			hasClientID = strings.Trim(val, `"'`) != ""
		}
	}
	return isDrive && hasClientID
}
