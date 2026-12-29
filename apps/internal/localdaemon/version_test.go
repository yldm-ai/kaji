package localdaemon

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A client numbers its own releases: a phone of version 0.2.3 must not take the computers of 0.2.2.113 for older ones.
func TestBundledVersion(t *testing.T) {
	for id, want := range map[string]string{"dev.yldm.kaji": "0.2.3", "dev.yldm.kaji.dev": "0.2.3", "ai.yldm.kaji": "", protocol.StudioAppID: "", "ai.yldm.kaji.next": ""} {
		if got := bundledVersion(core.AppInfo{ID: id, Version: "0.2.3"}); got != want {
			t.Errorf("bundledVersion of %s = %q, want %q", id, got, want)
		}
	}
}
