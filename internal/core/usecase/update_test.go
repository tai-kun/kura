package usecase

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestIsNewerVersion_SemVer200Precedence(t *testing.T) {
	// Act & Assert
	if !isNewerVersion("v1.0.0", "v1.0.0-rc.1") {
		t.Fatalf("expected stable 1.0.0 to be newer than 1.0.0-rc.1")
	}
	if isNewerVersion("v1.0.0-rc.1", "v1.0.0") {
		t.Fatalf("expected prerelease 1.0.0-rc.1 not to be newer than stable 1.0.0")
	}
	if isNewerVersion("v1.0.1-alpha.1", "v1.0.0") {
		t.Fatalf("expected stable 1.0.0 not to auto-upgrade to prerelease 1.0.1-alpha.1")
	}
	if isNewerVersion("v0.9.0", "v1.0.0") {
		t.Fatalf("expected downgrade 0.9.0 -> 1.0.0 to be rejected")
	}
	if !isNewerVersion("v1.0.0-rc.2", "v1.0.0-rc.1") {
		t.Fatalf("expected 1.0.0-rc.2 > 1.0.0-rc.1")
	}
}

func TestExtractUpgradeBinary_TarGzAndZipSafety(t *testing.T) {
	// Arrange
	tmp := t.TempDir()
	goodTar := filepath.Join(tmp, "good.tar.gz")
	writeTarGz(t, goodTar, []tarEntry{
		{name: "kura_linux_amd64", body: "elf-binary", typeflag: tar.TypeReg},
	})
	slipTar := filepath.Join(tmp, "slip.tar.gz")
	writeTarGz(t, slipTar, []tarEntry{
		{name: "../evil", body: "bad", typeflag: tar.TypeReg},
	})
	symlinkTar := filepath.Join(tmp, "sym.tar.gz")
	writeTarGz(t, symlinkTar, []tarEntry{
		{name: "kura", linkname: "/etc/passwd", typeflag: tar.TypeSymlink},
	})
	goodZip := filepath.Join(tmp, "good.zip")
	writeZip(t, goodZip, map[string]string{"kura_windows_arm64.exe": "pe-binary"})
	slipZip := filepath.Join(tmp, "slip.zip")
	writeZip(t, slipZip, map[string]string{"../kura.exe": "bad"})

	// Act
	extractedTar, errGoodTar := extractUpgradeBinary(goodTar, ".tar.gz", filepath.Join(tmp, "out-tar"), "linux", "amd64")
	_, errSlipTar := extractUpgradeBinary(slipTar, ".tar.gz", filepath.Join(tmp, "out-slip-tar"), "linux", "amd64")
	_, errSymTar := extractUpgradeBinary(symlinkTar, ".tar.gz", filepath.Join(tmp, "out-sym-tar"), "linux", "amd64")
	extractedZip, errGoodZip := extractUpgradeBinary(goodZip, ".zip", filepath.Join(tmp, "out-zip"), "windows", "arm64")
	_, errSlipZip := extractUpgradeBinary(slipZip, ".zip", filepath.Join(tmp, "out-slip-zip"), "windows", "amd64")

	// Assert
	if errGoodTar != nil || filepath.Base(extractedTar) != "kura_linux_amd64" {
		t.Fatalf("expected valid tar.gz extraction, got path=%q err=%v", extractedTar, errGoodTar)
	}
	if errSlipTar == nil {
		t.Fatalf("expected tar slip to be rejected")
	}
	if errSymTar == nil {
		t.Fatalf("expected symlink tar entry to be rejected")
	}
	if errGoodZip != nil || filepath.Base(extractedZip) != "kura_windows_arm64.exe" {
		t.Fatalf("expected valid zip extraction, got path=%q err=%v", extractedZip, errGoodZip)
	}
	if errSlipZip == nil {
		t.Fatalf("expected zip slip to be rejected")
	}
}

type tarEntry struct {
	name     string
	body     string
	linkname string
	typeflag byte
}

func writeTarGz(t *testing.T, dst string, entries []tarEntry) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create tar.gz: %v", err)
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o755,
			Size:     int64(len(e.body)),
			Typeflag: e.typeflag,
			Linkname: e.linkname,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if e.typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("write tar body: %v", err)
			}
		}
	}
	_ = tw.Close()
	_ = gz.Close()
}

func writeZip(t *testing.T, dst string, files map[string]string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer func() { _ = f.Close() }()
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write: %v", err)
		}
	}
	_ = zw.Close()
}
