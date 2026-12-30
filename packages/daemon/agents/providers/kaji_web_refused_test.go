//go:build !js

package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/proxyenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// asked are the requests that a server got.
type asked struct {
	mu   sync.Mutex
	list []string
}

func (a *asked) add(r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.list = append(a.list, r.URL.String())
}

func (a *asked) take() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	got := strings.Join(a.list, " ")
	a.list = nil
	return got
}

// kajiOutsideAndInside is a server on this computer, and an internet behind a proxy, where ?to= leads to another address. A test ends when the agent has run one tool with an address of its own choice.
func kajiOutsideAndInside(t *testing.T) (inside string, insideGot, outsideGot *asked) {
	t.Helper()
	insideGot, outsideGot = &asked{}, &asked{}
	in := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		insideGot.add(r)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "the secret of the house")
	}))
	t.Cleanup(in.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outsideGot.add(r)
		if to := r.URL.Query().Get("to"); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "from afar")
	}))
	t.Cleanup(proxy.Close)
	address, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyenv.Set(address, nil)
	t.Cleanup(func() { proxyenv.Set(nil, nil) })
	return in.URL, insideGot, outsideGot
}

// kajiRunsTool lets the agent call tool once and returns what the model read of it.
func kajiRunsTool(t *testing.T, options map[string]any, tool string, input map[string]any, change func(*TurnRequest)) string {
	t.Helper()
	srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
		if n == 1 {
			return kajiCalls(tool, input)
		}
		return kajiSays("read")
	})
	all := map[string]any{protocol.KajiAgentOptionBaseURL: srv.URL + "/v1/"}
	for k, v := range options {
		all[k] = v
	}
	conf := protocol.ProviderUserConf{Options: all}
	req := TurnRequest{Cwd: t.TempDir(), Prompt: "go", Model: "first", Mode: "full-access", Background: noBackground{}, Options: all,
		Launch: LaunchOverride{Env: map[string]string{protocol.KajiAgentAPIKeyEnv: kajiTestKey}}}
	if change != nil {
		change(&req)
	}
	if _, err := NewKajiProvider(conf, t.TempDir()).RunTurn(kajiTestContext(t), req, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	return srv.request(t, 1).text("tool")
}

// A tool that the settings, the user or the lack of anybody to ask forbid sends no request at all, wherever it would lead.
func TestKajiAgentSendsNothingWithoutLeave(t *testing.T) {
	inside, insideGot, outsideGot := kajiOutsideAndInside(t)
	for name, tc := range map[string]struct {
		change func(*TurnRequest)
		told   string
	}{
		"turned off": {func(r *TurnRequest) { r.Launch.DisallowedTools = []string{"WebFetch", "WebSearch"} }, "turned off"},
		"denied": {func(r *TurnRequest) {
			r.Mode = "default"
			r.AskPermission = func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
				return protocol.PermissionDeny, nil
			}
		}, "denied"},
		"nobody to ask":    {func(r *TurnRequest) { r.Mode = "default" }, "nobody can approve"},
		"only for reading": {func(r *TurnRequest) { r.ReadOnly = true }, "nobody can approve"},
	} {
		for tool, inputs := range map[string][]map[string]any{
			kajiFetchTool:  {{"url": inside}, {"url": "http://page.invalid/"}, {"url": "http://page.invalid/?to=" + inside}, {"url": "http://169.254.169.254/"}},
			kajiSearchTool: {{"query": "hours"}},
		} {
			for _, input := range inputs {
				options := protocol.SetKajiAgentWeb(nil, protocol.KajiAgentSearchSearXNG, inside, true)
				if got := kajiRunsTool(t, options, tool, input, tc.change); !strings.Contains(got, tc.told) {
					t.Errorf("%s, %s %v: the model read %q, want %q", name, tool, input, got, tc.told)
				}
				if in, out := insideGot.take(), outsideGot.take(); in+out != "" {
					t.Errorf("%s, %s %v: requests inside %q, outside %q", name, tool, input, in, out)
				}
			}
		}
	}
}

// With full access nobody looks at an address before it is fetched, so the tools themselves keep off what the user did not allow.
func TestKajiAgentKeepsOffTheNetworkOfItsComputer(t *testing.T) {
	inside, insideGot, outsideGot := kajiOutsideAndInside(t)
	const page = "http://page.invalid/"
	for _, tc := range []struct {
		local         bool
		address, told string
		inside        bool
		outside       string
	}{
		{address: page, told: "from afar", outside: page},
		{address: inside, told: errKajiLocalPage.Error()},
		{address: strings.Replace(inside, "127.0.0.1", "localhost", 1), told: errKajiLocalPage.Error()},
		{address: "http://169.254.169.254/", told: errKajiLocalPage.Error()},
		{address: "http://[fd00:ec2::254]/", told: errKajiLocalPage.Error()},
		{address: "http://[64:ff9b::169.254.169.254]/", told: errKajiLocalPage.Error()},
		{address: page + "?to=" + inside, told: errKajiLocalPage.Error(), outside: page + "?to=" + inside},
		{address: page + "?to=http://169.254.169.254/", told: errKajiLocalPage.Error(), outside: page + "?to=http://169.254.169.254/"},
		{local: true, address: inside, told: "the secret of the house", inside: true},
		{local: true, address: "http://169.254.169.254/", told: errKajiLinkLocal.Error()},
		{local: true, address: "http://[fd00:ec2::254]/", told: errKajiLinkLocal.Error()},
		{local: true, address: "http://[64:ff9b::169.254.169.254]/", told: errKajiLinkLocal.Error()},
		{local: true, address: page + "?to=" + inside, told: errKajiLedInside.Error(), outside: page + "?to=" + inside},
		{local: true, address: page + "?to=http://169.254.169.254/", told: errKajiLedInside.Error(), outside: page + "?to=http://169.254.169.254/"},
	} {
		got := kajiRunsTool(t, protocol.SetKajiAgentWeb(nil, "", "", tc.local), kajiFetchTool, map[string]any{"url": tc.address}, nil)
		if !strings.Contains(got, tc.told) {
			t.Errorf("%s, local pages %v: the model read %q, want %q", tc.address, tc.local, got, tc.told)
		}
		if in, out := insideGot.take(), outsideGot.take(); (in != "") != tc.inside || out != tc.outside {
			t.Errorf("%s, local pages %v: requests inside %q, outside %q", tc.address, tc.local, in, out)
		}
	}
}

// The user's search service cannot send the agent on, neither inside nor with the key to somebody else.
func TestKajiSearchFollowsNoRedirect(t *testing.T) {
	inside, insideGot, outsideGot := kajiOutsideAndInside(t)
	for _, to := range []string{inside, "http://169.254.169.254/", "http://other.invalid/"} {
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to, http.StatusFound) }))
		got := kajiRunsTool(t, protocol.SetKajiAgentWeb(nil, protocol.KajiAgentSearchSearXNG, service.URL, false), kajiSearchTool, map[string]any{"query": "hours"}, nil)
		service.Close()
		if !strings.Contains(got, "302") {
			t.Errorf("a search led to %s: the model read %q", to, got)
		}
		if in, out := insideGot.take(), outsideGot.take(); in+out != "" {
			t.Errorf("a search led to %s: requests inside %q, outside %q", to, in, out)
		}
	}
}
