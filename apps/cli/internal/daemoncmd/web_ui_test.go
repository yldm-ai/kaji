//go:build !js

package daemoncmd

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWebUILine: a release without a web app promises none, and the line names the ways to one.
func TestWebUILine(t *testing.T) {
	const none = "there is no web app for this version of kaji: release 1.2.0.3 has none"
	missing := webUILine(protocol.WebUIStatus{State: protocol.WebUIMissing, Error: none}, "127.0.0.1:6767")
	for _, want := range []string{none, "--web-ui-dir", "Docker image"} {
		if !strings.Contains(missing, want) {
			t.Errorf("%q does not say %q", missing, want)
		}
	}
	for state, line := range map[string]string{
		protocol.WebUIMissing:  missing,
		protocol.WebUIFetching: webUILine(protocol.WebUIStatus{State: protocol.WebUIFetching}, ""),
		"":                     webUILine(protocol.WebUIStatus{}, ""),
	} {
		if strings.Contains(line, "download") || strings.Contains(line, "keeps looking") {
			t.Errorf("%q promises a download: %q", state, line)
		}
	}
	if failed := webUILine(protocol.WebUIStatus{State: protocol.WebUIFailed, Error: "no network"}, ""); !strings.Contains(failed, "keeps looking") {
		t.Errorf("after an error the daemon tries again: %q", failed)
	}
}
