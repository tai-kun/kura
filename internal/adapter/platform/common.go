package platform

import (
	"bytes"
	"context"
	"encoding/xml"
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
