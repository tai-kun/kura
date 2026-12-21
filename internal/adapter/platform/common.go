package platform

import (
	"bytes"
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
)

//declscope:shared // shared locale detector across OS factories
type envLocaleDetector struct{}

func (d *envLocaleDetector) Detect(context.Context) string { return detectLocaleFromEnv() }

//declscope:shared // shared XML text escaper used by macOS launchd plist rendering and cross-OS tests
func escapeXMLText(s string) (string, error) {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(s)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

//declscope:shared // shared atomic file writer used by Linux systemd and macOS launchd schedulers
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".kura-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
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
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // parent directory of app-managed scheduler file for fsync
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
