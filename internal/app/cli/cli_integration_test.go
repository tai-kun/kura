//declscope:namespace cli

package cli

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tai-kun/kura/internal/core/domain"
)

func TestCLI_RealHeadlessBinaryCheckEnvAndDiag(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not found in PATH")
	}

	// Arrange: build the real kura-headless binary from repository root.
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	dir := t.TempDir()
	binName := "kura-headless"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(dir, binName)
	buildCmd := exec.Command("go", "build", "-tags", "headless", "-o", binPath, ".") //nolint:gosec // builds local repo headless binary in test temp dir
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build -tags headless failed: %v\n%s", err, out)
	}

	env := append(os.Environ(),
		"XDG_CONFIG_HOME="+filepath.Join(dir, "config"),
		"XDG_DATA_HOME="+filepath.Join(dir, "data"),
		"XDG_CACHE_HOME="+filepath.Join(dir, "cache"),
	)

	// Act 1: version
	verCmd := exec.Command(binPath, "version") //nolint:gosec // test-built kura-headless binary
	verCmd.Env = env
	verOut, err := verCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("kura-headless version failed: %v\n%s", err, verOut)
	}
	if !strings.Contains(string(verOut), "kura ") {
		t.Fatalf("unexpected version output: %q", verOut)
	}

	// Act 2: check-env --json (real DefaultEnvChecker against real restic/rclone in PATH)
	_, resticInPath := exec.LookPath("restic")
	envCmd := exec.Command(binPath, "check-env", "--json") //nolint:gosec // test-built kura-headless binary
	envCmd.Env = env
	envOut, err := envCmd.Output()
	if resticInPath == nil {
		if err != nil {
			t.Fatalf("kura-headless check-env --json failed with restic in PATH: %v", err)
		}
	} else if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			t.Fatalf("kura-headless check-env --json unexpected error without restic: %v", err)
		}
	}
	var health domain.EnvHealth
	if err := json.Unmarshal(envOut, &health); err != nil {
		t.Fatalf("unmarshal check-env JSON: %v\nraw=%s", err, envOut)
	}
	if resticInPath == nil && !health.Restic.Available {
		t.Fatalf("expected restic.available=true when restic is in PATH: %+v", health.Restic)
	}
	if resticInPath != nil && health.Restic.Available {
		t.Fatalf("expected restic.available=false when restic is absent: %+v", health.Restic)
	}
	if _, err := exec.LookPath("rclone"); err == nil && !health.Rclone.Available {
		t.Fatalf("expected rclone.available=true when rclone is in PATH: %+v", health.Rclone)
	}

	// Act 3: diag --out <zip> (real DiagnosticsUseCase + real ZIP assembly)
	diagZip := filepath.Join(dir, "diagnostics.zip")
	diagCmd := exec.Command(binPath, "diag", "--out", diagZip) //nolint:gosec // test-built kura-headless binary
	diagCmd.Env = env
	if diagOut, err := diagCmd.CombinedOutput(); err != nil {
		t.Fatalf("kura-headless diag failed: %v\n%s", err, diagOut)
	}
	zr, err := zip.OpenReader(diagZip)
	if err != nil {
		t.Fatalf("open diagnostics zip: %v", err)
	}
	defer func() { _ = zr.Close() }()
	foundHealth := false
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "health.json") {
			foundHealth = true
			break
		}
	}
	if !foundHealth {
		t.Fatalf("expected health.json inside diagnostics ZIP")
	}
}
