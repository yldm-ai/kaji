package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/mod/module"
)

const (
	attempts = 5
	// maxWait is the longest wait for a rate limit. A longer one fails the check, which then runs again the next day.
	maxWait = 15 * time.Minute
)

// client asks the public services. Only GitHub gets the token.
type client struct {
	http     *http.Client
	token    string
	requests atomic.Int64
	sleep    func(context.Context, time.Duration) error
}

func newClient(token string) *client {
	return &client{http: &http.Client{Timeout: 30 * time.Second}, token: token, sleep: func(ctx context.Context, d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}}
}

var errNotFound = errors.New("not found")

// get returns the body of a 200 and errNotFound for 404 and 410. Everything else is tried again and then an error, so that an answer that is missing never counts as "no advisories".
func (c *client) get(ctx context.Context, address string) ([]byte, http.Header, error) {
	for attempt := 1; ; attempt++ {
		body, header, wait, err := c.try(ctx, address)
		if err == nil || errors.Is(err, errNotFound) || wait < 0 || attempt == attempts {
			return body, header, err
		}
		if wait > maxWait {
			return nil, nil, fmt.Errorf("%w; it asks to wait %s", err, wait.Round(time.Second))
		}
		if err := c.sleep(ctx, max(wait, time.Second<<attempt)); err != nil {
			return nil, nil, err
		}
	}
}

// try sends one request. On an error, wait is what the server asks for, or negative when another try is useless.
func (c *client) try(ctx context.Context, address string) (body []byte, header http.Header, wait time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, -1, err
	}
	if c.token != "" && req.URL.Scheme == "https" && req.URL.Host == "api.github.com" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	c.requests.Add(1)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, 0, err
	}
	defer resp.Body.Close()
	if body, err = io.ReadAll(resp.Body); err != nil {
		return nil, nil, 0, fmt.Errorf("%s: %w", address, err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return body, resp.Header, 0, nil
	case http.StatusNotFound, http.StatusGone:
		return nil, nil, -1, errNotFound
	}
	err = fmt.Errorf("%s: %s", address, resp.Status)
	limited := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden && (resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0" || bytes.Contains(body, []byte("rate limit")))
	switch {
	case limited:
		return nil, nil, limitWait(resp.Header, time.Now()), err
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout:
		return nil, nil, 0, err
	}
	return nil, nil, -1, err
}

// limitWait follows https://docs.github.com/rest/using-the-rest-api/best-practices-for-using-the-rest-api: Retry-After, then the reset of the limit, and a minute when there is neither.
func limitWait(h http.Header, now time.Time) time.Duration {
	after := h.Get("Retry-After")
	if seconds, err := strconv.Atoi(after); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(after); err == nil {
		return max(0, at.Sub(now))
	}
	if reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && h.Get("X-RateLimit-Remaining") == "0" {
		return max(0, time.Unix(reset, 0).Sub(now)) + time.Second
	}
	return time.Minute
}

// each calls do for all items, at most workers at a time, and stops at the first error.
func each[T any](ctx context.Context, workers int, items []T, do func(context.Context, T) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	slots := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, item := range items {
		slots <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := do(ctx, item); err != nil {
				cancel(err)
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}

var (
	githubURL      = regexp.MustCompile(`(?i)(?:^|//|@|www\.)github\.com[/:]([\w.-]+/[\w.-]+)`)
	npmShorthand   = regexp.MustCompile(`^(?:github:)?([\w.-]+/[\w.-]+)$`)
	nextPage       = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)
	uncheckedOwner = []string{"nsgo-dev", "oneo-dev", "yldm-ai"}
)

// unchecked reports whether a package or repository is ours. Nothing outside may be asked about these, because some are private.
func unchecked(name string) bool {
	owner, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(name), "github.com/"), "@"), "/")
	return slices.Contains(uncheckedOwner, owner)
}

func githubRepository(address string) string {
	if m := githubURL.FindStringSubmatch(address); m != nil {
		return strings.ToLower(strings.TrimSuffix(m[1], ".git"))
	}
	return ""
}

// repository finds the GitHub repository of a package, as owner/name in lower case, or "" when it has none.
func (c *client) repository(ctx context.Context, p pkg, version string) (string, error) {
	if p.ecosystem == "npm" {
		return c.npmRepository(ctx, p.name, version)
	}
	if strings.HasPrefix(p.name, "github.com/") {
		return githubRepository(p.name), nil
	}
	path, err := module.EscapePath(p.name)
	if err != nil {
		return "", err
	}
	escaped, err := module.EscapeVersion("v" + strings.TrimPrefix(version, "v"))
	if err != nil {
		return "", err
	}
	body, _, err := c.get(ctx, "https://proxy.golang.org/"+path+"/@v/"+escaped+".info")
	if err != nil && !errors.Is(err, errNotFound) {
		return "", err
	}
	if err == nil {
		var info struct{ Origin struct{ URL string } }
		if err := json.Unmarshal(body, &info); err != nil {
			return "", fmt.Errorf("%s: %w", p.name, err)
		}
		if repo := githubRepository(info.Origin.URL); repo != "" {
			return repo, nil
		}
	}
	body, _, err = c.get(ctx, "https://"+p.name+"?go-get=1")
	if errors.Is(err, errNotFound) {
		return "", nil
	}
	return goGetRepository(body, p.name), err
}

// goGetRepository reads the go-import and go-source tags of a page the way the go command does: as lenient XML, up to the body.
func goGetRepository(page []byte, path string) string {
	d := xml.NewDecoder(bytes.NewReader(page))
	d.Strict = false
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	for {
		t, err := d.RawToken()
		if err != nil {
			return ""
		}
		e, ok := t.(xml.StartElement)
		if ok && strings.EqualFold(e.Name.Local, "body") {
			return ""
		}
		if !ok || !strings.EqualFold(e.Name.Local, "meta") {
			continue
		}
		attr := map[string]string{}
		for _, a := range e.Attr {
			attr[strings.ToLower(a.Name.Local)] = a.Value
		}
		fields := strings.Fields(attr["content"])
		if name := attr["name"]; name != "go-import" && name != "go-source" || len(fields) == 0 || path != fields[0] && !strings.HasPrefix(path, fields[0]+"/") {
			continue
		}
		for _, f := range fields[1:] {
			if repo := githubRepository(f); repo != "" {
				return repo
			}
		}
	}
}

func (c *client) npmRepository(ctx context.Context, name, version string) (string, error) {
	body, _, err := c.get(ctx, "https://registry.npmjs.org/"+strings.Replace(name, "/", "%2F", 1)+"/"+url.PathEscape(version))
	if errors.Is(err, errNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var manifest struct{ Repository json.RawMessage }
	if err := json.Unmarshal(body, &manifest); err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	var object struct{ URL string }
	var address string
	// The field is a string or an object. Anything else names no repository.
	if json.Unmarshal(manifest.Repository, &object) != nil {
		_ = json.Unmarshal(manifest.Repository, &address)
	}
	address = cmp.Or(object.URL, address)
	if m := npmShorthand.FindStringSubmatch(address); m != nil {
		return strings.ToLower(m[1]), nil
	}
	return githubRepository(address), nil
}

// advisory is what GET /repos/{owner}/{repo}/security-advisories returns, as far as it is used here.
type advisory struct {
	ID              string          `json:"ghsa_id"`
	CVE             string          `json:"cve_id"`
	URL             string          `json:"html_url"`
	Summary         string          `json:"summary"`
	Severity        string          `json:"severity"`
	Published       string          `json:"published_at"`
	Updated         string          `json:"updated_at"`
	Withdrawn       string          `json:"withdrawn_at"`
	Vulnerabilities []vulnerability `json:"vulnerabilities"`
}

type vulnerability struct {
	Package struct {
		Ecosystem string `json:"ecosystem"`
		Name      string `json:"name"`
	} `json:"package"`
	Range   string `json:"vulnerable_version_range"`
	Patched string `json:"patched_versions"`
}

// advisories returns the published advisories of a repository, and errNotFound when there is no such repository.
func (c *client) advisories(ctx context.Context, repo string) ([]advisory, error) {
	var all []advisory
	for address := "https://api.github.com/repos/" + repo + "/security-advisories?state=published&per_page=100"; address != ""; {
		body, header, err := c.get(ctx, address)
		if err != nil {
			return nil, err
		}
		var page []advisory
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("%s: %w", address, err)
		}
		all = append(all, page...)
		address = ""
		if m := nextPage.FindStringSubmatch(header.Get("Link")); m != nil {
			address = m[1]
		}
	}
	return all, nil
}

// inOSV reports whether the OSV database has the advisory. Its reviewed ranges are then better than the ones here, and `make vulnerabilities` reports it.
func (c *client) inOSV(ctx context.Context, id string) (bool, error) {
	return c.exists(ctx, "https://api.osv.dev/v1/vulns/"+url.PathEscape(id))
}

// isModule reports whether path is a Go module of its own.
func (c *client) isModule(ctx context.Context, path string) (bool, error) {
	escaped, err := module.EscapePath(path)
	if err != nil {
		return false, nil
	}
	return c.exists(ctx, "https://proxy.golang.org/"+escaped+"/@latest")
}

func (c *client) exists(ctx context.Context, address string) (bool, error) {
	_, _, err := c.get(ctx, address)
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	return err == nil, err
}
