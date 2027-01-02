//go:build unix && !ios && !android

package rollout

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// download lets a node get the build from the target, with a stand-in for ssh that runs the command here.
func download(t *testing.T, target Target, b Build) (string, error) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nfor c; do :; done\nexec /bin/sh -c \"$c\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_HOME", "")
	const platform = "linux/amd64"
	p := b.Binaries[platform]
	return sshtunnel.RunDelivered(t.Context(), sshtunnel.Target{Host: "box"}, sshtunnel.LocalBinary{Path: "gone", SHA256: p.SHA256, Size: p.Size}, "", b.name(platform),
		func(ctx context.Context) (string, error) { return target.Link(ctx, b, platform) }, "apply")
}

// A host that is slow to download gets the rest of the build over SSH, but not the host of a canary, which shows that the published files work.
func TestASlowDownloadIsFinishedOverSSH(t *testing.T) {
	for _, orSSH := range []bool{true, false} {
		tools, home := t.TempDir(), t.TempDir()
		for name, script := range map[string]string{
			"ssh":   "#!/bin/sh\nfor c; do :; done\nexec /bin/sh -c \"$c\"\n",
			"sleep": "#!/bin/sh\n",
			// It brings the first half and then nothing more.
			"curl": "#!/bin/sh\ncat >/dev/null\nfor a; do [ \"$last\" = -o ] && out=$a; last=$a; done\n[ -s \"$out\" ] || head -c 50000 \"$BUILD\" >\"$out\"\nexit 28\n",
		} {
			if err := os.WriteFile(filepath.Join(tools, name), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		content := []byte("#!/bin/sh\necho \"ran $*\"\nexit 0\n" + strings.Repeat("0123456789abcdef", 6_000))
		build := filepath.Join(t.TempDir(), "kaji")
		if err := os.WriteFile(build, content, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("BUILD", build)
		t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("HOME", home)
		t.Setenv("KAJI_HOME", "")
		sum := sha256.Sum256(content)
		bin := sshtunnel.LocalBinary{Path: build, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}
		link := func(context.Context) (string, error) { return "https://example.com/kaji", nil }
		out, err := deliver(t.Context(), sshtunnel.Target{Host: "box"}, bin, "", "build", link, orSSH, []string{"apply"})
		if orSSH {
			if err != nil || !strings.HasSuffix(out, " apply\n") {
				t.Errorf("%q, %v", out, err)
			}
			continue
		}
		var be *sshtunnel.BootstrapError
		if !errors.As(err, &be) || be.Code != sshtunnel.ErrTransferIncomplete {
			t.Errorf("a canary: %q, %v", out, err)
		}
		if left, _ := filepath.Glob(filepath.Join(home, ".kaji", "daemon-builds", ".partial-*")); len(left) != 1 {
			t.Errorf("the next try has %v to go on from", left)
		}
	}
}

// bucket is an S3 server with one bucket.
type bucket struct {
	sync.Mutex
	objects map[string]object
	puts    int
	clock   time.Time
}

type object struct {
	data   []byte
	sha256 string
	at     time.Time
}

func (s *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	signed := strings.Contains(r.Header.Get("Authorization"), "Credential=key-id/") && !strings.Contains(r.URL.RawQuery, "X-Amz")
	link := strings.HasPrefix(r.URL.Query().Get("X-Amz-Credential"), "key-id/") && r.URL.Query().Get("X-Amz-Expires") == "900" && r.Method == http.MethodGet
	key, ok := strings.CutPrefix(r.URL.Path, "/builds/")
	if !signed && !link || !ok && r.URL.Path != "/builds" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch o, found := s.objects[key]; {
	case r.Method == http.MethodPut:
		data, _ := io.ReadAll(r.Body)
		s.puts++
		s.clock = s.clock.Add(time.Minute)
		s.objects[key] = object{data, r.Header.Get("x-amz-meta-sha256"), s.clock}
	case r.Method == http.MethodDelete:
		delete(s.objects, key)
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Query().Get("list-type") == "2":
		type entry struct {
			Key          string
			LastModified time.Time
		}
		res := struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []entry
		}{}
		for k, o := range s.objects {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				res.Contents = append(res.Contents, entry{k, o.at})
			}
		}
		_ = xml.NewEncoder(w).Encode(res)
	case !found:
		w.WriteHeader(http.StatusNotFound)
	default:
		w.Header().Set("Content-Length", strconv.Itoa(len(o.data)))
		w.Header().Set("x-amz-meta-sha256", o.sha256)
		if r.Method == http.MethodGet {
			_, _ = w.Write(o.data)
		}
	}
}

func (s *bucket) folders() []string {
	s.Lock()
	defer s.Unlock()
	var out []string
	for k := range s.objects {
		out = append(out, k[:strings.LastIndex(k, "/")])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func setR2Credentials(t *testing.T, id, secret string) {
	for _, name := range []string{"AWS_PROFILE", "AWS_SESSION_TOKEN", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI"} {
		t.Setenv(name, "")
	}
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))
	t.Setenv("AWS_ACCESS_KEY_ID", id)
	t.Setenv("AWS_SECRET_ACCESS_KEY", secret)
}

func TestR2(t *testing.T) {
	setR2Credentials(t, "key-id", "hunter2")
	s := &bucket{objects: map[string]object{"kaji-rollout/notes/mine.txt": {}, "other/file": {}}, clock: time.Now()}
	srv := httptest.NewServer(s)
	defer srv.Close()
	target, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "r2", R2: protocol.RolloutR2Config{Endpoint: srv.URL, Bucket: "builds"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	first := testBuild(t, commit(0))
	for range 2 {
		if err := target.Upload(t.Context(), first); err != nil {
			t.Fatal(err)
		}
	}
	if s.puts != len(protocol.RolloutPlatforms) {
		t.Fatalf("%d uploads, want one for each platform", s.puts)
	}
	link, err := target.Link(t.Context(), first, "linux/amd64")
	if err != nil || strings.Contains(link, "hunter2") {
		t.Fatalf("link %q, %v", link, err)
	}
	if out, err := download(t, target, first); err != nil || !strings.HasSuffix(out, "linux/amd64 apply\n") {
		t.Fatalf("%q, %v", out, err)
	}

	// Someone emptied the folder: the build is uploaded again when a node needs it.
	delete(s.objects, "kaji-rollout/"+first.uploadID()+"/kaji-cli-linux-amd64")
	if _, err := download(t, target, first); err != nil {
		t.Fatal(err)
	}
	// Someone replaced a file: no node runs it.
	key := "kaji-rollout/" + first.uploadID() + "/kaji-cli-linux-amd64"
	o := s.objects[key]
	o.data = []byte(strings.Replace(string(o.data), "echo", "exit", 1))
	s.objects[key] = o
	var be *sshtunnel.BootstrapError
	if _, err := download(t, target, first); !errors.As(err, &be) || be.Code != sshtunnel.ErrChecksumMismatch {
		t.Fatalf("error %v", err)
	}

	var want []string
	for i := 1; i <= 4; i++ {
		b := testBuild(t, commit(i))
		if err := errors.Join(target.Upload(t.Context(), b), target.Prune(t.Context(), b)); err != nil {
			t.Fatal(err)
		}
		want = append(want, "kaji-rollout/"+b.uploadID())
	}
	want = append(want[1:], "kaji-rollout/notes", "other")
	if got := s.folders(); !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}

// releases is the part of GitHub's API that a rollout uses.
type releases struct {
	sync.Mutex
	url    string
	next   int64
	list   []*github.RepositoryRelease
	files  map[int64][]byte
	tags   []string
	failOn string
	// faults is how many uploads of failOn fail, or 0 for all of them. Each leaves an unfinished file.
	faults int
	// keep is the tag of a release that cannot be removed.
	keep   string
	seen   []string
	latest string
}

func (s *releases) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	if id, ok := strings.CutPrefix(r.URL.Path, "/signed/"); ok {
		n, _ := strconv.ParseInt(id, 10, 64)
		_, _ = w.Write(s.files[n])
		return
	}
	if r.Header.Get("Authorization") != "Bearer gh-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/repos/o/r/")
	part := strings.Split(path, "/")
	byID := func(id string) int {
		return slices.IndexFunc(s.list, func(rel *github.RepositoryRelease) bool { return strconv.FormatInt(rel.ID, 10) == id })
	}
	s.next++
	switch {
	case r.Method == http.MethodGet && path == "releases":
		_ = json.NewEncoder(w).Encode(s.list)
	case r.Method == http.MethodGet && path == "releases/latest":
		for _, rel := range s.list {
			if rel.TagName == s.latest {
				_ = json.NewEncoder(w).Encode(rel)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "git/ref/tags/"):
		if !slices.Contains(s.tags, part[3]) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(github.Reference{Ref: new("refs/tags/" + part[3])})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "releases/tags/"):
		for _, rel := range s.list {
			if rel.TagName == part[2] && !rel.Draft {
				_ = json.NewEncoder(w).Encode(rel)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "releases/assets/"):
		http.Redirect(w, r, s.url+"/signed/"+part[2], http.StatusFound)
	case r.Method == http.MethodGet && len(part) == 3 && part[2] == "assets":
		_ = json.NewEncoder(w).Encode(s.list[byID(part[1])].Assets)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "releases/assets/"):
		for _, rel := range s.list {
			rel.Assets = slices.DeleteFunc(rel.Assets, func(a *github.ReleaseAsset) bool { return strconv.FormatInt(a.GetID(), 10) == part[2] })
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && path == "releases":
		var req github.CreateReleaseRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.seen = append(s.seen, fmt.Sprintf("draft=%v prerelease=%v latest=%s %s", *req.Draft, *req.Prerelease, *req.MakeLatest, *req.TargetCommitish))
		rel := &github.RepositoryRelease{ID: s.next, TagName: req.TagName, Draft: *req.Draft, Prerelease: *req.Prerelease, Body: req.Body, CreatedAt: github.Timestamp{Time: time.Now()}}
		s.list = append(s.list, rel)
		_ = json.NewEncoder(w).Encode(rel)
	case r.Method == http.MethodPost && len(part) == 3 && part[2] == "assets":
		name := r.URL.Query().Get("name")
		data, _ := io.ReadAll(r.Body)
		if slices.ContainsFunc(s.list[byID(part[1])].Assets, func(a *github.ReleaseAsset) bool { return a.GetName() == name }) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		if name == s.failOn {
			if s.faults--; s.faults == 0 {
				s.failOn = ""
			}
			rel := s.list[byID(part[1])]
			rel.Assets = append(rel.Assets, &github.ReleaseAsset{ID: new(s.next), Name: &name, State: new("starter")})
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		s.files[s.next] = data
		a := &github.ReleaseAsset{ID: new(s.next), Name: &name, Size: new(len(data)), State: new("uploaded")}
		rel := s.list[byID(part[1])]
		rel.Assets = append(rel.Assets, a)
		_ = json.NewEncoder(w).Encode(a)
	case r.Method == http.MethodPatch:
		var req github.UpdateReleaseRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		rel := s.list[byID(part[1])]
		if rel.Draft {
			s.tags = append(s.tags, rel.TagName)
		}
		rel.Draft, rel.Prerelease, rel.PublishedAt = false, *req.Prerelease, &github.Timestamp{Time: time.Unix(s.next, 0)}
		if *req.MakeLatest == "true" {
			s.latest = rel.TagName
		}
		_ = json.NewEncoder(w).Encode(rel)
	case r.Method == http.MethodDelete && part[0] == "releases":
		i := byID(part[1])
		if s.list[i].TagName == s.keep {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		s.list = slices.Delete(s.list, i, i+1)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "git/refs/tags/"):
		s.tags = slices.DeleteFunc(s.tags, func(tag string) bool { return tag == part[3] })
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func (s *releases) names() []string {
	var out []string
	for _, rel := range s.list {
		out = append(out, rel.TagName)
	}
	return out
}

func TestGitHub(t *testing.T) {
	t.Setenv("GH_TOKEN", "gh-token")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	s := &releases{files: map[int64][]byte{}, next: 100, list: []*github.RepositoryRelease{
		{ID: 1, TagName: "v0.2.0.1"},
		{ID: 2, TagName: "kaji-rollout-by-hand", Prerelease: true},
	}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	s.url = srv.URL
	made, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "github"}, "git@github.com:o/r.git")
	if err != nil {
		t.Fatal(err)
	}
	target := made.(*gitHub)
	target.pause = 0
	base := srv.URL + "/"
	if target.client, err = github.NewClient(github.WithAuthToken("gh-token"), github.WithURLs(&base, &base)); err != nil {
		t.Fatal(err)
	}

	// An upload that breaks off is visible to nobody, and the next one starts over.
	first := testBuild(t, commit(0))
	s.failOn = "kaji-cli-linux-arm64"
	if err := target.Upload(t.Context(), first); err == nil || !strings.Contains(err.Error(), s.failOn) {
		t.Fatalf("error %v", err)
	}
	if len(s.tags) != 0 {
		t.Fatalf("published %v", s.tags)
	}
	s.failOn = ""
	for range 2 {
		if err := target.Upload(t.Context(), first); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := s.names(), []string{"v0.2.0.1", "kaji-rollout-by-hand", tagOf(first)}; !slices.Equal(got, want) {
		t.Fatalf("releases %v, want %v", got, want)
	}
	if want := "draft=true prerelease=true latest=false " + first.Commit; s.seen[1] != want {
		t.Fatalf("created %q, want %q", s.seen[1], want)
	}
	if out, err := download(t, target, first); err != nil || !strings.HasSuffix(out, "linux/amd64 apply\n") {
		t.Fatalf("%q, %v", out, err)
	}
	// Someone deleted the release: it is made again when a node needs it.
	s.list, s.tags = s.list[:2], nil
	if _, err := download(t, target, first); err != nil {
		t.Fatal(err)
	}

	want := []string{"v0.2.0.1", "kaji-rollout-by-hand"}
	for i := 1; i <= 4; i++ {
		b := testBuild(t, commit(i))
		if err := errors.Join(target.Upload(t.Context(), b), target.Prune(t.Context(), b)); err != nil {
			t.Fatal(err)
		}
		if i > 1 {
			want = append(want, tagOf(b))
		}
	}
	if got := s.names(); !slices.Equal(got, want) || !slices.Equal(s.tags, want[2:]) {
		t.Fatalf("releases %v and tags %v, want %v", got, s.tags, want)
	}
}

// uploads answers the n-th upload (from 0) with the n-th status. A release has no files.
type uploads struct {
	status []int
	n      int
}

func (u *uploads) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := http.StatusOK, "[]"
	if r.Method == http.MethodPost {
		code, body = u.status[u.n], "{}"
		u.n++
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestGitHubUploadsAFileAgainAfterAFault(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(file, []byte("kaji"), 0o600); err != nil {
		t.Fatal(err)
	}
	const pause = 5 * time.Second
	stopped := errors.New("the rollout was stopped")
	for name, tc := range map[string]struct {
		status []int
		stop   time.Duration // when the context ends, if it does
		took   time.Duration
		fails  int // the status in the error, or 0
	}{
		"taken":                  {status: []int{201}},
		"refused":                {status: []int{422}, fails: 422},
		"a fault":                {status: []int{503, 201}, took: pause},
		"two faults":             {status: []int{503, 502}, took: pause, fails: 502},
		"refused after a fault":  {status: []int{503, 422}, took: pause, fails: 422},
		"stopped before a retry": {status: []int{503}, stop: time.Second, took: time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// One upload too many fails as out of range and panics.
				got := &uploads{status: tc.status}
				client, err := github.NewClient(github.WithTransport(got))
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)
				if tc.stop > 0 {
					time.AfterFunc(tc.stop, func() { cancel(stopped) })
				}
				start := time.Now()
				err = (&gitHub{client: client, owner: "o", repo: "r", pause: pause}).attach(ctx, 1, file, "kaji")
				if took := time.Since(start); got.n != len(tc.status) || took != tc.took {
					t.Errorf("%d uploads in %s, want %d in %s", got.n, took, len(tc.status), tc.took)
				}
				switch fault, ok := errors.AsType[*github.ErrorResponse](err); {
				case tc.stop > 0:
					if err != stopped {
						t.Errorf("error %v, want the cause of the context", err)
					}
				case tc.fails == 0:
					if err != nil {
						t.Error(err)
					}
				case !ok || fault.Response.StatusCode != tc.fails || err.Error() != fault.Error():
					t.Errorf("error %v, want GitHub's own with status %d", err, tc.fails)
				}
			})
		})
	}
}

// patches answers the changes of a release: a draft is made and its files are taken, then the n-th change gets the n-th status, and 0 is a lost connection.
type patches struct {
	status      []int
	n, uploaded int
}

func (p *patches) RoundTrip(r *http.Request) (*http.Response, error) {
	code := http.StatusCreated
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/assets"):
		p.uploaded++
	case r.Method == http.MethodPatch:
		code = p.status[p.n]
		p.n++
	}
	if code == 0 {
		return nil, errors.New("read: operation timed out")
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id": 7}`)), Request: r}, nil
}

// Files that are up already stay there when the call that publishes them is lost.
func TestGitHubPublishesAgainWithoutNewUploads(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(file, []byte("kaji"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		status []int
		fails  bool
	}{
		"published":              {status: []int{200}},
		"lost connections":       {status: []int{0, 0, 200}},
		"a fault":                {status: []int{502, 200}},
		"refused":                {status: []int{403}, fails: true},
		"no connection for long": {status: []int{0, 0, 0, 0}, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// One change too many is out of range and panics.
				got := &patches{status: tc.status}
				client, err := github.NewClient(github.WithTransport(got))
				if err != nil {
					t.Fatal(err)
				}
				err = (&gitHub{client: client, owner: "o", repo: "r", pause: 5 * time.Second}).create(t.Context(), github.CreateReleaseRequest{TagName: "v1"}, map[string]string{"kaji": file})
				if (err != nil) != tc.fails || got.n != len(tc.status) || got.uploaded != 1 {
					t.Errorf("error %v after %d changes and %d uploads, want %d and 1", err, got.n, got.uploaded, len(tc.status))
				}
			})
		})
	}
}

// A connection that is lost without a word ends the call over it soon.
func TestGitHubNoticesALostConnection(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	var lost atomic.Bool
	pass := func(to, from net.Conn) {
		buf := make([]byte, 32<<10)
		for {
			n, err := from.Read(buf)
			if err != nil {
				_ = to.Close()
				return
			}
			if !lost.Load() {
				_, _ = to.Write(buf[:n])
			}
		}
	}
	go func() {
		for {
			in, err := proxy.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				_ = in.Close()
				return
			}
			go pass(out, in)
			go pass(in, out)
		}
	}()

	tr := gitHubTransport(100*time.Millisecond, 200*time.Millisecond)
	t.Cleanup(tr.CloseIdleConnections)
	tr.Proxy = nil
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, proxy.Addr().String())
	}
	get := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		if err != nil {
			return err
		}
		resp, err := tr.RoundTrip(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.ProtoMajor != 2 {
			t.Errorf("HTTP/%d, want 2", resp.ProtoMajor)
		}
		return nil
	}
	if err := get(); err != nil {
		t.Fatal(err)
	}
	lost.Store(true)
	if err := get(); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error %v, want the loss of the connection", err)
	}
	lost.Store(false)
	if err := get(); err != nil {
		t.Errorf("the next call, which needs a new connection: %v", err)
	}
}

func TestNewTargetSaysWhatIsMissing(t *testing.T) {
	setR2Credentials(t, "", "")
	t.Setenv("GH_TOKEN", "gh-token")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	bucket := protocol.RolloutR2Config{Endpoint: "https://x.r2.cloudflarestorage.com", Bucket: "b"}
	for _, c := range []struct {
		config       protocol.RolloutConfig
		source, want string
	}{
		{protocol.RolloutConfig{Target: "ftp"}, "", "unknown rollout.target"},
		{protocol.RolloutConfig{Target: "r2"}, "", "rollout.r2.endpoint"},
		{protocol.RolloutConfig{Target: "r2", R2: bucket}, "", "AWS_ACCESS_KEY_ID"},
		{protocol.RolloutConfig{Target: "github"}, "/srv/git/kaji", "rollout.github.repo"},
		{protocol.RolloutConfig{Target: "github"}, "https://git.example.com/o/r", "rollout.github.repo"},
		{protocol.RolloutConfig{Target: "release"}, "https://github.com/o/r", "only from the releases of"},
		{protocol.RolloutConfig{Target: "release"}, "https://git.example.com/yldm-ai/kaji", "only from the releases of"},
		{protocol.RolloutConfig{Target: "github", GitHub: protocol.RolloutGitHubConfig{Repo: "just-a-name"}}, "", "owner/name"},
	} {
		if target, err := NewTarget(t.Context(), c.config, c.source); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, %v", c.config, target, err)
		}
	}
	for _, name := range []string{"", "ssh"} {
		if target, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: name}, ""); target != nil || err != nil {
			t.Errorf("%q: %v, %v", name, target, err)
		}
	}
	// Another repository does not have the commit, so the tag cannot point to it.
	target, err := NewTarget(t.Context(), protocol.RolloutConfig{Target: "github", GitHub: protocol.RolloutGitHubConfig{Repo: "me/builds"}}, "https://github.com/o/r")
	if err != nil || target.(*gitHub).tagCommit || target.String() != "the GitHub releases of me/builds" {
		t.Fatalf("%+v, %v", target, err)
	}
}

func TestNoNodeIsAskedBeforeTheUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, node := t.TempDir(), rolled()
		f := &fixture{head: "c0", nodes: []Node{node}, start: time.Now()}
		target := &fakeTarget{err: errors.New("offline")}
		ctx, cancel := context.WithCancel(t.Context())
		r := f.runner(t, dir)
		r.Target = target
		done := make(chan error, 1)
		go func() { done <- r.Watch(ctx) }()
		pause(time.Second)
		f.head = "c1"
		pause(10 * time.Minute)
		st := state(t, dir)
		if len(node.calls) != 0 || st.Rollout.Phase != PhaseUploading || st.Rollout.Error != "upload to the shelf: offline" || st.Pending == nil {
			t.Fatalf("calls %v, state %+v, rollout %+v", node.calls, st, st.Rollout)
		}
		if target.uploads < 5 || target.uploads > 9 {
			t.Fatalf("%d uploads in 8 minutes, want one a minute", target.uploads)
		}
		// A build that cannot be uploaded does not hold back the next merge.
		f.head = "c2"
		target.err = nil
		pause(4 * time.Minute)
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		// Old builds that stay do no harm.
		if ro := state(t, dir).Rollout; ro.Commit != "c2" || ro.Phase != PhaseDone || ro.Error != "" || fmt.Sprint(node.calls) != "[c2 new]" {
			t.Fatalf("rollout %+v, calls %v", ro, node.calls)
		}
	})
}
