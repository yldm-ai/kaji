package state

import (
	"net/url"
	"runtime"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProblemURL(t *testing.T) {
	s := NewMobileTestState(t)
	s.ServerInfo = core.NewSignalFunc(s.Scope, protocol.ServerInfoPayload{ServerID: "srv_private", Hostname: "studio-of-someone", Version: "0.2.1"}, nil)
	got := s.ProblemURL()
	u, err := url.Parse(got)
	if err != nil || !strings.HasPrefix(got, ProblemPage+"?") {
		t.Fatalf("%q, %v", got, err)
	}
	body := u.Query().Get("body")
	for _, want := range []string{"### What happened\n", "- daemon 0.2.1\n", runtime.GOOS, runtime.GOARCH} {
		if !strings.Contains(body, want) {
			t.Errorf("%q lacks %q", body, want)
		}
	}
	for _, private := range []string{"srv_private", "studio-of-someone"} {
		if strings.Contains(body, private) {
			t.Errorf("%q names %q", body, private)
		}
	}
}
