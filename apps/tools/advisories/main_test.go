package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// web answers requests from memory. An address without an answer gets a 404.
type web struct {
	mu      sync.Mutex
	answers map[string]func(try int) (status int, header http.Header, body string)
	tries   map[string]int
	auth    map[string]string
}

func (w *web) RoundTrip(req *http.Request) (*http.Response, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	address := req.URL.String()
	w.tries[address]++
	w.auth[req.URL.Host] = req.Header.Get("Authorization")
	status, header, body := http.StatusNotFound, http.Header{}, ""
	if answer := w.answers[address]; answer != nil {
		status, header, body = answer(w.tries[address])
	}
	if status == 0 {
		return nil, errors.New("connection reset")
	}
	return &http.Response{StatusCode: status, Status: strconv.Itoa(status), Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func ok(body string) func(int) (int, http.Header, string) {
	return func(int) (int, http.Header, string) { return 200, http.Header{}, body }
}

func status(code int) func(int) (int, http.Header, string) {
	return func(int) (int, http.Header, string) { return code, http.Header{}, "" }
}

func fakeClient(answers map[string]func(int) (int, http.Header, string)) (*client, *web, *[]time.Duration) {
	w := &web{answers: answers, tries: map[string]int{}, auth: map[string]string{}}
	c := newClient("secret")
	c.http = &http.Client{Transport: w}
	var mu sync.Mutex
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		waits = append(waits, d)
		return nil
	}
	return c, w, &waits
}

// fakeScanner stands in for OSV-Scanner: it lists the packages, and compares them with the records in the database.
func fakeScanner(t *testing.T, packages []match) scanner {
	return func(_ context.Context, db string, args ...string) ([]match, error) {
		if len(args) > 0 {
			return packages, nil
		}
		var found []match
		for _, ecosystem := range []string{"Go", "npm"} {
			archive, err := zip.OpenReader(filepath.Join(db, "osv-scalibr", ecosystem, "all.zip"))
			if err != nil {
				return nil, err
			}
			defer archive.Close()
			for _, file := range archive.File {
				in, err := file.Open()
				if err != nil {
					return nil, err
				}
				var r record
				if err := json.NewDecoder(in).Decode(&r); err != nil {
					return nil, err
				}
				for _, a := range r.Affected {
					var spans []span
					for _, e := range a.Ranges {
						s := span{low: e.Events[0]["introduced"]}
						if len(e.Events) > 1 {
							s.high, s.last = e.Events[1]["fixed"], false
							if last := e.Events[1]["last_affected"]; last != "" {
								s.high, s.last = last, true
							}
						}
						spans = append(spans, s)
					}
					for _, p := range packages {
						if p.pkg == (pkg{a.Package.Ecosystem, a.Package.Name}) && affects(spans, p.version) {
							found = append(found, match{p.pkg, p.version, r.ID})
						}
					}
				}
			}
		}
		return found, nil
	}
}

const github = "https://api.github.com/repos/"
const published = "/security-advisories?state=published&per_page=100"

func advisoryJSON(id, ecosystem, name, affected, patched string) string {
	data, _ := json.Marshal(map[string]any{"ghsa_id": id, "cve_id": nil, "withdrawn_at": nil, "html_url": "https://github.com/advisory/" + id, "severity": "high", "summary": "", "updated_at": "2026-12-01T00:00:00Z",
		"vulnerabilities": []any{map[string]any{"package": map[string]any{"ecosystem": ecosystem, "name": name}, "vulnerable_version_range": affected, "patched_versions": patched}}})
	return string(data)
}

var inUse = []match{
	{pkg{"Go", "github.com/aws/aws-sdk-go-v2"}, "1.50.0", ""},
	{pkg{"Go", "github.com/moby/moby/api"}, "1.55.0", ""},
	{pkg{"Go", "github.com/nsgo-dev/nsgo"}, "0.8.1", ""},
	{pkg{"Go", "github.com/gone/gone"}, "1.0.0", ""},
	{pkg{"Go", "golang.org/x/mod"}, "0.44.0", ""},
	{pkg{"Go", "stdlib"}, "1.27.5", ""},
	{pkg{"npm", "undici"}, "7.0.0", ""},
	{pkg{"npm", "undici"}, "7.9.0", ""},
	{pkg{"Docker", "alpine"}, "3", ""},
}

func answers() map[string]func(int) (int, http.Header, string) {
	const page2 = "https://api.github.com/repositories/1/security-advisories?after=x"
	return map[string]func(int) (int, http.Header, string){
		"https://registry.npmjs.org/undici/7.9.0":                                  ok(`{"repository":{"type":"git","url":"git+https://github.com/nodejs/undici.git"}}`),
		"https://proxy.golang.org/golang.org/x/mod/@v/v0.44.0.info":                ok(`{"Version":"v0.44.0","Origin":{"VCS":"git","URL":"https://go.googlesource.com/mod"}}`),
		"https://golang.org/x/mod?go-get=1":                                        ok(`<meta name="go-import" content="golang.org/x/mod git https://go.googlesource.com/mod">`),
		github + "moby/moby" + published:                                           ok("[" + advisoryJSON("GHSA-moby", "go", "github.com/moby/moby/v2", "<=v2.0.0-beta.28", "v2.0.0-beta.29") + "]"),
		github + "aws/aws-sdk-go-v2" + published:                                   ok("[" + advisoryJSON("GHSA-aws1", "go", "github.com/aws/aws-sdk-go-v2/service/s3", "< 1.60.0", "") + "," + advisoryJSON("GHSA-aws2", "go", "github.com/aws/aws-sdk-go-v2/aws", "< 1.60.0", "") + "]"),
		"https://proxy.golang.org/github.com/aws/aws-sdk-go-v2/service/s3/@latest": ok("{}"),
		github + "nodejs/undici" + published: func(int) (int, http.Header, string) {
			return 200, http.Header{"Link": {"<" + page2 + `>; rel="next"`}}, "[" + advisoryJSON("GHSA-osv", "npm", "undici", "< 8.0.0", "8.0.0") + "]"
		},
		page2:                                   ok("[" + advisoryJSON("GHSA-new", "npm", "undici", "7.0.0 < 7.5.0", "7.5.0\n::error::x") + "]"),
		"https://api.osv.dev/v1/vulns/GHSA-osv": ok("{}"),
	}
}

func TestRun(t *testing.T) {
	c, w, _ := fakeClient(answers())
	var out bytes.Buffer
	if err := run(t.Context(), c, fakeScanner(t, inUse), &out); !errors.Is(err, errFound) {
		t.Fatalf("run: %v", err)
	}
	const want = `Advisories about versions in use: 2

github.com/aws/aws-sdk-go-v2 1.50.0
  https://github.com/advisory/GHSA-aws2, high, no fixed version named

undici 7.0.0
  https://github.com/advisory/GHSA-new, high, fixed in 7.5.0 ::error::x

Advisories that a person has to look at: 1

github.com/moby/moby/api 1.55.0
  https://github.com/advisory/GHSA-moby, high, fixed in v2.0.0-beta.29
    the advisory is about github.com/moby/moby/v2

GitHub has no repository gone/gone.

Not covered, because no GitHub repository is known for them: golang.org/x/mod.

`
	if got, _, _ := strings.Cut(out.String(), "Checked "); got != want {
		t.Errorf("output:\n%s", got)
	}
	for address := range w.tries {
		if strings.Contains(address, "nsgo") {
			t.Errorf("%s names one of our modules", address)
		}
	}
	for host, auth := range w.auth {
		if (host == "api.github.com") != (auth == "Bearer secret") {
			t.Errorf("%s got the authorization %q", host, auth)
		}
	}
}

func TestRunPassesWithoutFindings(t *testing.T) {
	c, _, _ := fakeClient(answers())
	if err := run(t.Context(), c, fakeScanner(t, inUse[4:5]), io.Discard); err != nil {
		t.Error(err)
	}
}

// Every service that stays away has to fail the check, whatever it was asked.
func TestRunFailsWithoutAnAnswer(t *testing.T) {
	for _, address := range []string{
		"https://registry.npmjs.org/undici/7.9.0",
		"https://proxy.golang.org/golang.org/x/mod/@v/v0.44.0.info",
		"https://golang.org/x/mod?go-get=1",
		github + "nodejs/undici" + published,
		"https://api.github.com/repositories/1/security-advisories?after=x",
		"https://api.osv.dev/v1/vulns/GHSA-new",
		"https://proxy.golang.org/github.com/aws/aws-sdk-go-v2/service/s3/@latest",
	} {
		for _, code := range []int{0, 401, 403, 429, 500} {
			all := answers()
			all[address] = status(code)
			c, w, _ := fakeClient(all)
			if err := run(t.Context(), c, fakeScanner(t, inUse), io.Discard); err == nil || errors.Is(err, errFound) {
				t.Errorf("%s answers %d: %v", address, code, err)
			}
			if tries := w.tries[address]; (tries == attempts) != (code != 401 && code != 403) {
				t.Errorf("%s answers %d and is asked %d times", address, code, tries)
			}
		}
	}
	c, _, _ := fakeClient(answers())
	scan := func(context.Context, string, ...string) ([]match, error) { return nil, nil }
	if err := run(t.Context(), c, scan, io.Discard); err == nil {
		t.Error("an empty inventory passes")
	}
}

func TestGetTriesAgain(t *testing.T) {
	reset := strconv.FormatInt(time.Now().Add(3*time.Minute).Unix(), 10)
	for _, test := range []struct {
		about    string
		code     int
		header   map[string]string
		min, max time.Duration
	}{
		{"a broken connection", 0, nil, 2 * time.Second, 2 * time.Second},
		{"an error of the server", 502, nil, 2 * time.Second, 2 * time.Second},
		{"Retry-After", 429, map[string]string{"Retry-After": "40"}, 40 * time.Second, 40 * time.Second},
		{"Retry-After with 403", 403, map[string]string{"Retry-After": "40"}, 40 * time.Second, 40 * time.Second},
		{"no limit left", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": reset}, 2 * time.Minute, 4 * time.Minute},
		{"a limit without a time", 429, nil, time.Minute, time.Minute},
	} {
		c, _, waits := fakeClient(map[string]func(int) (int, http.Header, string){"https://example.com/": func(try int) (int, http.Header, string) {
			if try > 1 {
				return 200, http.Header{}, "answer"
			}
			h := http.Header{}
			for k, v := range test.header {
				h.Set(k, v)
			}
			return test.code, h, ""
		}})
		body, _, err := c.get(t.Context(), "https://example.com/")
		if err != nil || string(body) != "answer" {
			t.Errorf("%s: %q, %v", test.about, body, err)
		}
		if len(*waits) != 1 || (*waits)[0] < test.min || (*waits)[0] > test.max {
			t.Errorf("%s: it waits %v", test.about, *waits)
		}
	}

	c, _, waits := fakeClient(map[string]func(int) (int, http.Header, string){"https://example.com/": func(int) (int, http.Header, string) {
		return 429, http.Header{"Retry-After": {"3600"}}, ""
	}})
	if _, _, err := c.get(t.Context(), "https://example.com/"); err == nil || len(*waits) != 0 {
		t.Errorf("a wait of an hour: %v after %v", err, *waits)
	}
}

func TestRepository(t *testing.T) {
	for _, test := range []struct {
		pkg     pkg
		address string
		body    string
		want    string
	}{
		{pkg{"Go", "github.com/Moby/moby/api"}, "", "", "moby/moby"},
		{pkg{"Go", "go.uber.org/Zap"}, "https://proxy.golang.org/go.uber.org/!zap/@v/v1.0.0.info", `{"Origin":{"URL":"https://github.com/uber-go/zap"}}`, "uber-go/zap"},
		{pkg{"Go", "gopkg.in/yaml.v3"}, "https://gopkg.in/yaml.v3?go-get=1", `<html><head><meta name="go-import" content="gopkg.in/yaml.v3 git https://gopkg.in/yaml.v3"><meta name="go-source" content="gopkg.in/yaml.v3 _ https://github.com/go-yaml/yaml/tree/v3.0.1{/dir} x"></head>`, "go-yaml/yaml"},
		{pkg{"Go", "example.com/a"}, "https://example.com/a?go-get=1", `<meta name=go-import content="example.com/other git https://github.com/a/other"><body><meta name="go-import" content="example.com/a git https://github.com/a/body">`, ""},
		{pkg{"npm", "@scope/a"}, "https://registry.npmjs.org/@scope%2Fa/1.0.0", `{"repository":"github:Scope/a"}`, "scope/a"},
		{pkg{"npm", "a"}, "https://registry.npmjs.org/a/1.0.0", `{"repository":"scope/a"}`, "scope/a"},
		{pkg{"npm", "a"}, "https://registry.npmjs.org/a/1.0.0", `{"repository":{"url":"git@github.com:scope/a.git"}}`, "scope/a"},
		{pkg{"npm", "a"}, "https://registry.npmjs.org/a/1.0.0", `{"repository":{"url":"https://github.com/scope/a/tree/main/b"}}`, "scope/a"},
		{pkg{"npm", "a"}, "https://registry.npmjs.org/a/1.0.0", `{"repository":{"url":"https://gitlab.com/scope/a"}}`, ""},
		{pkg{"npm", "a"}, "https://registry.npmjs.org/a/1.0.0", `{"repository":{"url":"https://notgithub.com/scope/a"}}`, ""},
		{pkg{"npm", "a"}, "https://registry.npmjs.org/a/1.0.0", `{}`, ""},
	} {
		c, _, _ := fakeClient(map[string]func(int) (int, http.Header, string){test.address: ok(test.body)})
		if got, err := c.repository(t.Context(), test.pkg, "1.0.0"); got != test.want || err != nil {
			t.Errorf("%s with %s: %q, %v", test.pkg.name, test.body, got, err)
		}
	}
}

func TestParseReport(t *testing.T) {
	const twice = `{"package":{"name":"undici","version":"7.0.0","ecosystem":"npm"},"vulnerabilities":[{"id":"GHSA-a#0"},{"id":"GHSA-b#0"}]}`
	found, err := parseReport([]byte(`{"results":[{"packages":[` + twice + `]},{"packages":[` + twice + `,{"package":{"name":"a","version":"1.0.0","ecosystem":"npm"}}]}]}`))
	if err != nil || len(found) != 3 || found[0] != (match{pkg{"npm", "a"}, "1.0.0", ""}) || found[2].id != "GHSA-b#0" {
		t.Errorf("%+v, %v", found, err)
	}
}
