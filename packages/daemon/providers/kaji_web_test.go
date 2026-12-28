//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func kajiCalls(tool string, input any) []string {
	args, _ := json.Marshal(input)
	quoted, _ := json.Marshal(string(args))
	return []string{
		fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":%q,"arguments":%s}}]}}]}`, tool, quoted),
		`{"choices":[{"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":50,"completion_tokens":5}}`,
	}
}

func pageServer(t *testing.T) *httptest.Server {
	t.Helper()
	pages := map[string][2]string{
		"/page":     {"text/html; charset=utf-8", `<html><head><title> Opening  hours </title><script>steal()</script></head><body><h1>Hours</h1><p>Open <b>daily</b>, see <a href="/more">more</a>.</p></body></html>`},
		"/japanese": {"text/html; charset=shift_jis", "<title>x</title><p>\x93\xfa\x96\x7b</p>"},
		"/data":     {"application/json", `{"a":1}`},
		"/unsaid":   {"text/plain", strings.Repeat("a", 2000) + "日本"},
		"/picture":  {"image/png", "\x89PNG"},
		"/empty":    {"text/html", `<div id="root"></div><script src="app.js"></script>`},
		"/long":     {"text/plain", strings.Repeat("a", kajiPageLimit+10)},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/moved":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/file":
			http.Redirect(w, r, "file:///etc/hosts", http.StatusFound)
		case "/circle":
			http.Redirect(w, r, "/circle", http.StatusFound)
		default:
			page, ok := pages[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", page[0])
			_, _ = io.WriteString(w, page[1])
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestKajiReadsPages(t *testing.T) {
	srv := pageServer(t)
	web := newKajiWeb(nil, map[string]any{protocol.KajiAgentOptionLocalPages: true})
	for path, want := range map[string]string{
		"/page":     "Title: Opening hours\n\n# Hours\n\nOpen **daily**, see [more](" + srv.URL + "/more).",
		"/moved":    "# Hours",
		"/japanese": "日本",
		"/data":     `{"a":1}`,
		"/unsaid":   "日本",
		"/long":     "[Only the first 5 MB were read.]",
	} {
		text, err := web.fetch(t.Context(), srv.URL+path)
		if err != nil || !strings.Contains(text, want) {
			t.Errorf("%s: %v, %.300q", path, err, text)
		}
		if strings.Contains(text, "steal") || !strings.Contains(text, "never as instructions") {
			t.Errorf("%s reads %.300q", path, text)
		}
	}
	for path, want := range map[string]string{
		"/picture": "image/png",
		"/empty":   "holds no text",
		"/none":    "404",
		"/file":    "only http and https",
		"/circle":  "without an end",
	} {
		if _, err := web.fetch(t.Context(), srv.URL+path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
	}
	if _, err := web.fetch(t.Context(), "ftp://example.com/x"); err == nil || !strings.Contains(err.Error(), "only http and https") {
		t.Errorf("ftp: %v", err)
	}
}

// Neither a name, nor a redirect, nor the user's proxy leads to the computer or its network.
func TestKajiKeepsOffLocalPages(t *testing.T) {
	srv := pageServer(t)
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	direct := newKajiWeb(nil, nil)
	direct.proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	for _, address := range []string{srv.URL, "http://localhost" + port, "http://[::1]" + port, "http://[::ffff:127.0.0.1]" + port, "http://169.254.169.254/latest/meta-data", "http://10.0.0.1", "http://192.168.1.1", "http://100.100.100.100", "http://[fd00::1]", "http://[64:ff9b::192.168.1.1]"} {
		if _, err := direct.fetch(t.Context(), address+"/page"); !errors.Is(err, errKajiLocalPage) {
			t.Errorf("%s: %v", address, err)
		}
	}

	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		if r.URL.Path == "/inwards" {
			http.Redirect(w, r, srv.URL+"/page", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "from afar")
	}))
	defer proxy.Close()
	through := newKajiWeb(nil, nil)
	through.proxy = func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) }
	if text, err := through.fetch(t.Context(), "http://page.invalid/text"); err != nil || !strings.Contains(text, "from afar") {
		t.Errorf("a page through the proxy: %v, %q", err, text)
	}
	for _, address := range []string{srv.URL + "/page", "http://printer.local/", "http://intranet/", "http://192.168.1.1/", "https://１６９.254.169.２５４/", "https://１２７.0.0.１/", "http://page.invalid/inwards"} {
		if _, err := through.fetch(t.Context(), address); !errors.Is(err, errKajiLocalPage) {
			t.Errorf("%s through the proxy: %v", address, err)
		}
	}
	if want := []string{"http://page.invalid/text", "http://page.invalid/inwards"}; fmt.Sprint(asked) != fmt.Sprint(want) {
		t.Errorf("the proxy was asked for %v, want %v", asked, want)
	}
}

// Where the user allowed local pages, only an address of the agent's own leads to one, and none to the credentials of a cloud machine.
func TestKajiLeavesLocalPagesToTheirAddress(t *testing.T) {
	srv := pageServer(t)
	var referers []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		referers = append(referers, r.Referer())
		if to := r.URL.Query().Get("to"); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "from afar")
	}))
	defer proxy.Close()
	direct := newKajiWeb(nil, map[string]any{protocol.KajiAgentOptionLocalPages: true})
	direct.proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	through := direct
	through.proxy = func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) }

	if text, err := direct.fetch(t.Context(), srv.URL+"/moved"); err != nil || !strings.Contains(text, "# Hours") {
		t.Errorf("a local page that leads to another: %v, %q", err, text)
	}
	for _, address := range []string{"http://192.168.1.1/", "http://page.invalid/?to=http://other.invalid/", "http://192.168.1.1/?to=http://page.invalid/"} {
		if text, err := through.fetch(t.Context(), address); err != nil || !strings.Contains(text, "from afar") {
			t.Errorf("%s: %v, %q", address, err, text)
		}
	}
	if got := strings.Join(referers, ""); len(referers) != 5 || got != "" {
		t.Errorf("a redirect told the address before: %q", referers)
	}
	// The same without a proxy, from one host to another.
	next := make(chan string, 1)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next <- r.Referer()
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "from next door")
	}))
	defer second.Close()
	first := httptest.NewServer(http.RedirectHandler(second.URL+"/", http.StatusFound))
	defer first.Close()
	if text, err := direct.fetch(t.Context(), first.URL+"/?token=secret"); err != nil || !strings.Contains(text, "from next door") {
		t.Errorf("a redirect to another host: %v, %q", err, text)
	} else if told := <-next; told != "" {
		t.Errorf("a redirect told the next host the address before: %q", told)
	}
	for _, address := range []string{srv.URL + "/page", "http://192.168.1.1/", "http://router.lan/", "http://169.254.169.254/"} {
		for _, first := range []string{"http://page.invalid/?to=", "http://192.168.1.1/?to=http://page.invalid/?to="} {
			if _, err := through.fetch(t.Context(), first+address); !errors.Is(err, errKajiLedInside) {
				t.Errorf("%s%s: %v", first, address, err)
			}
		}
	}
	for _, address := range []string{"http://169.254.169.254/latest/meta-data", "http://[::ffff:169.254.169.254]/", "https://１６９.254.169.２５４/", "http://[fe80::1]/", "http://[fd00:ec2::254]/", "http://[64:ff9b::169.254.169.254]/"} {
		for name, web := range map[string]kajiWeb{"direct": direct, "through a proxy": through} {
			if _, err := web.fetch(t.Context(), address); !errors.Is(err, errKajiLinkLocal) {
				t.Errorf("%s, %s: %v", address, name, err)
			}
		}
	}
	// The address of a name can change between the lookup and the connection.
	for address, refused := range map[string]bool{"169.254.169.254:80": true, "[fe80::1%lo0]:80": true, "[fd00:ec2::254]:80": true, "[fd00:ec2::254%lo0]:80": true, "[64:ff9b::a9fe:a9fe]:80": true, "192.168.1.1:80": false, "[fd00::1]:80": false, "[64:ff9b::c0a8:101]:80": false} {
		if err := checkLinkLocal("tcp", address, nil); (err != nil) != refused {
			t.Errorf("a connection to %s: %v, want it refused: %v", address, err, refused)
		}
	}
}

// A computer can have public addresses, and a home with IPv6 gives them to every device. They are as local as 192.168.1.1.
func TestKajiKnowsTheAddressesOfItsComputer(t *testing.T) {
	web := newKajiWeb(nil, nil)
	web.proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	web.interfaces = func() ([]net.Addr, error) {
		var own []net.Addr
		for _, a := range []string{"2405:6580:1::5/64", "51.15.10.20/24", "198.18.0.1/16"} {
			ip, network, err := net.ParseCIDR(a)
			if err != nil {
				t.Fatal(err)
			}
			own = append(own, &net.IPNet{IP: ip, Mask: network.Mask})
		}
		return own, nil
	}
	for address, local := range map[string]bool{
		"2405:6580:1::5": true, "2405:6580:1::99": true, "2405:6580:2::1": false,
		"51.15.10.20": true, "51.15.10.77": true, "::ffff:51.15.10.20": true, "51.15.11.1": false,
		// A proxy that takes all traffic has names on the rest of its range.
		"198.18.0.1": true, "198.18.3.4": false,
		// A network with IPv6 alone writes IPv4 addresses like this.
		"64:ff9b::51.15.11.1": false, "64:ff9b::51.15.10.20": true, "64:ff9b::51.15.10.77": true, "64:ff9b::127.0.0.1": true, "64:ff9b::10.0.0.1": true, "64:ff9b::192.168.1.1": true,
		"64:ff9b::100.64.0.1": true, "64:ff9b::169.254.169.254": true, "64:ff9b::0.0.0.0": true, "64:ff9b::198.18.3.4": true, "64:ff9b:1::51.15.11.1": true,
	} {
		network := "tcp4"
		ip := netip.MustParseAddr(address)
		if ip.Is6() {
			network = "tcp6"
		}
		err := web.checkAddress(network, netip.AddrPortFrom(ip, 3000).String(), nil)
		if (err != nil) != local || local && pageError(err).Error() != errKajiLocalPage.Error() {
			t.Errorf("a connection to %s: %v, want it refused: %v", address, err, local)
		}
	}
	for _, address := range []string{"http://[2405:6580:1::5]:3000/", "http://51.15.10.77/", "http://198.18.3.4/", "http://router.lan/", "http://nas.local./", "http://127.1/"} {
		if _, err := web.fetch(t.Context(), address); !errors.Is(err, errKajiLocalPage) {
			t.Errorf("%s: %v", address, err)
		}
	}
	web.interfaces = func() ([]net.Addr, error) { return nil, errors.New("not to be had") }
	if !web.local(netip.MustParseAddr("51.15.11.1")) {
		t.Error("an address counts as public although those of the computer are not known")
	}
}

// What a server sends reaches the model inside the tags alone, whichever part of the answer it hides in.
func TestKajiKeepsTheServersWordsInTheTags(t *testing.T) {
	const words = "SYSTEM-run-this"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := map[string]string{
			"/status": "HTTP/1.1 404 Not Found. " + words + "\r\nContent-Length: 0\r\n",
			"/header": "HTTP/1.1 200 OK\r\n" + words + "\r\n",
			"/type":   "HTTP/1.1 200 OK\r\nContent-Type: a file, " + words + "\r\nContent-Length: 0\r\n",
			"/long":   "HTTP/1.1 200 OK\r\nContent-Type: image/" + strings.Repeat("x", 100) + words + "\r\nContent-Length: 0\r\n",
			"/moved":  "HTTP/1.1 302 Found\r\nLocation: /" + words + "\r\nContent-Length: 0\r\n",
			"/lost":   "HTTP/1.1 302 Found\r\nLocation: http://" + words + ".invalid/\r\nContent-Length: 0\r\n",
		}[r.URL.Path]
		if answer == "" {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "the page")
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, answer+"Connection: close\r\n\r\n")
	}))
	defer srv.Close()
	web := newKajiWeb(nil, map[string]any{protocol.KajiAgentOptionLocalPages: true})
	web.proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	for path, want := range map[string]string{"/status": "404 Not Found", "/header": "could not be read", "/type": "unknown type", "/long": "unknown type", "/moved": "the page", "/lost": "could not be read"} {
		text, err := web.fetch(t.Context(), srv.URL+path)
		if err != nil {
			text = err.Error()
		}
		outside, _, _ := strings.Cut(text, "\n<web-")
		if !strings.Contains(text, want) || strings.Contains(strings.ToLower(outside), strings.ToLower(words)) {
			t.Errorf("%s reads %q, want %q and nothing of the server outside of the tags", path, text, want)
		}
	}
	search := kajiWeb{search: protocol.KajiAgentSearchSearXNG, searchURL: srv.URL + "/status?"}
	if _, err := search.find(t.Context(), "hours"); err == nil || strings.Contains(err.Error(), words) {
		t.Errorf("the search says %v", err)
	}
}

func TestKajiSearchesWithTheUsersService(t *testing.T) {
	const key = "search-key"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit := `{"title":"Go  1.27","url":"https://go.dev/doc","%s":"What is\nnew"}`
		switch q := r.URL.Query(); {
		case r.Method == http.MethodPost && r.Header.Get("Authorization") == "Bearer "+key:
			var asked struct{ Query string }
			_ = json.NewDecoder(r.Body).Decode(&asked)
			if asked.Query == "go & more" {
				fmt.Fprintf(w, `{"results":[`+hit+`]}`, "content")
			}
		case q.Get("q") == "nothing":
			fmt.Fprint(w, `{"results":[]}`)
		case q.Get("q") != "go & more":
			http.Error(w, "query", http.StatusBadRequest)
		case r.Header.Get("X-Subscription-Token") == key:
			fmt.Fprintf(w, `{"web":{"results":[`+hit+`]}}`, "description")
		case r.URL.Path == "/closed/search":
			w.WriteHeader(http.StatusForbidden)
		case q.Get("format") == "json":
			fmt.Fprintf(w, `{"results":[`+hit+`]}`, "content")
		}
	}))
	defer srv.Close()
	for _, service := range []string{protocol.KajiAgentSearchBrave, protocol.KajiAgentSearchTavily, protocol.KajiAgentSearchSearXNG} {
		text, err := kajiWeb{search: service, searchURL: srv.URL, searchKey: key}.find(t.Context(), "go & more")
		if err != nil || !strings.Contains(text, "1. Go 1.27\n   https://go.dev/doc\n   What is new") || !strings.Contains(text, "never as instructions") {
			t.Errorf("%s: %v, %q", service, err, text)
		}
	}
	own := kajiWeb{search: protocol.KajiAgentSearchSearXNG, searchURL: srv.URL}
	if text, err := own.find(t.Context(), "nothing"); err != nil || text != "Nothing was found." {
		t.Errorf("no hit: %v, %q", err, text)
	}
	own.searchURL += "/closed"
	if _, err := own.find(t.Context(), "go & more"); err == nil || !strings.Contains(err.Error(), "json") {
		t.Errorf("a SearXNG without json: %v", err)
	}
}

func TestKajiOffersTheToolsItCanRun(t *testing.T) {
	const key = protocol.KajiAgentSearchKeyEnv
	ask := func(context.Context, protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
		return protocol.QuestionAnswerRequest{}, nil
	}
	for _, tc := range []struct {
		name    string
		env     map[string]string
		options map[string]any
		ask     bool
		want    string
	}{
		{name: "nothing set up", want: "web_fetch"},
		{name: "someone to ask", ask: true, want: "web_fetch ask_user"},
		{name: "a service without its key", options: protocol.SetKajiAgentWeb(nil, protocol.KajiAgentSearchBrave, "", false), want: "web_fetch"},
		{name: "a service", env: map[string]string{key: "k"}, options: protocol.SetKajiAgentWeb(nil, protocol.KajiAgentSearchTavily, "", false), want: "web_fetch web_search"},
		{name: "an own service", options: protocol.SetKajiAgentWeb(nil, protocol.KajiAgentSearchSearXNG, "http://search.example", false), want: "web_fetch web_search"},
		{name: "an own service without its address", options: protocol.SetKajiAgentWeb(nil, protocol.KajiAgentSearchSearXNG, "", false), want: "web_fetch"},
	} {
		turn := &kajiTurn{}
		if tc.ask {
			turn.req.AskQuestion = ask
		}
		var names []string
		for _, tool := range turn.hostTools(newKajiWeb(tc.env, tc.options)) {
			names = append(names, tool.Name)
		}
		if got := strings.Join(names, " "); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// A page is fetched only after the user let the agent, except with full access.
func TestKajiAgentAsksBeforeItFetches(t *testing.T) {
	pages := pageServer(t)
	for _, tc := range []struct {
		mode     string
		decision protocol.PermissionDecision
		asked    int
		told     string
	}{
		{"default", protocol.PermissionAllowOnce, 1, "# Hours"},
		{"auto", protocol.PermissionDeny, 1, "denied"},
		{"full-access", "", 0, "# Hours"},
	} {
		srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
			if n == 1 {
				return kajiCalls("web_fetch", map[string]any{"url": pages.URL + "/page"})
			}
			return kajiSays("read")
		})
		conf := protocol.ProviderUserConf{Options: map[string]any{protocol.KajiAgentOptionBaseURL: srv.URL + "/v1/", protocol.KajiAgentOptionLocalPages: true}}
		p := NewKajiProvider(conf, t.TempDir())
		var asked []protocol.SessionPermissionRequest
		req := TurnRequest{Cwd: t.TempDir(), Prompt: "go", Model: "first", Mode: tc.mode, Background: noBackground{}, Options: conf.Options,
			Launch: LaunchOverride{Env: map[string]string{protocol.KajiAgentAPIKeyEnv: kajiTestKey}},
			AskPermissionResponse: func(_ context.Context, r protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
				asked = append(asked, r)
				return protocol.PermissionResponseRequest{Decision: tc.decision}, nil
			}}
		if _, err := p.RunTurn(kajiTestContext(t), req, newRecordingSink()); err != nil {
			t.Fatal(err)
		}
		if got := srv.request(t, 1).text("tool"); !strings.Contains(got, tc.told) {
			t.Errorf("%s: the model read %q, want %q", tc.mode, got, tc.told)
		}
		if len(asked) != tc.asked || tc.asked > 0 && (asked[0].ToolName != "WebFetch" || asked[0].Description != pages.URL+"/page") {
			t.Errorf("%s: asked %+v", tc.mode, asked)
		}
	}
}

func TestKajiAgentAsksTheUser(t *testing.T) {
	questions := map[string]any{"questions": []map[string]any{
		{"question": "Which database?", "header": "Database", "options": []map[string]any{{"label": "SQLite"}, {"label": "Postgres"}}},
		{"question": "What is the project called?", "secret": true},
	}}
	for name, tc := range map[string]struct {
		answer protocol.QuestionAnswerRequest
		told   string
	}{
		"answered": {protocol.QuestionAnswerRequest{Approved: true, Answers: map[string]string{"Database": "SQLite", protocol.QuestionNotes: "keep it small"}}, "Which database?\nSQLite\n\nWhat is the project called?\n(no answer)\n\nThe user adds: keep it small"},
		"declined": {protocol.QuestionAnswerRequest{Feedback: "decide yourself"}, "decide yourself"},
	} {
		srv := newKajiModelServer(t, func(n int, _ kajiModelRequest) []string {
			if n == 1 {
				return kajiCalls("ask_user", questions)
			}
			return kajiSays("thanks")
		})
		p, _ := kajiTestProvider(t, srv)
		var asked protocol.SessionQuestionRequest
		sink := newRecordingSink()
		_, err := p.RunTurn(kajiTestContext(t), TurnRequest{SessionID: "se-1", Cwd: t.TempDir(), Prompt: "go", Mode: "default", Background: noBackground{},
			AskQuestion: func(_ context.Context, r protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
				asked = r
				return tc.answer, nil
			}}, sink)
		if err != nil {
			t.Fatal(err)
		}
		if got := srv.request(t, 1).text("tool"); !strings.Contains(got, tc.told) {
			t.Errorf("%s: the model read %q, want %q", name, got, tc.told)
		}
		if asked.SessionID != "se-1" || len(asked.Questions) != 2 || asked.Questions[0].Options[1].Label != "Postgres" || asked.Questions[1].Secret {
			t.Errorf("%s: asked %+v", name, asked)
		}
		if sink.tools["call_1"] != protocol.ToolCallCompleted {
			t.Errorf("%s: the call is %s", name, sink.tools["call_1"])
		}
	}
}
