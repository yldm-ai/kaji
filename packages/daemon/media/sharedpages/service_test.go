//go:build !js

package sharedpages_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/media/sharedpages"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	key = "kjp_key-of-the-test"
	// otherKey belongs to somebody else on the same server.
	otherKey = "kjp_another-key"
)

// fakeServer answers as apps/pages does.
type fakeServer struct {
	*httptest.Server
	bodies  []string
	pages   []map[string]any
	fail    string
	deleted bool
	// others are the pages of otherKey, and withdrawn says that the server takes key no longer.
	others    []map[string]any
	withdrawn bool
	// most is how many bytes a request may have, 0 for any number.
	most int64
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{deleted: true}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refuse := func(status int, code string) {
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"code":%q,"message":"no: %s"}}`, code, code)
		}
		if r.Header.Get("Authorization") == "Bearer "+otherKey && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"pages": f.others, "limits": map[string]any{"days": 90}})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+key || f.withdrawn {
			refuse(401, "unauthorized")
			return
		}
		if f.fail != "" {
			refuse(409, f.fail)
			return
		}
		if f.most > 0 && r.ContentLength > f.most {
			refuse(413, "too_large")
			return
		}
		var body map[string]any
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			f.bodies = append(f.bodies, string(raw))
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("the daemon sent %q", raw)
			}
		}
		id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/pages"), "/")
		at := slices.IndexFunc(f.pages, func(p map[string]any) bool { return p["id"] == id })
		if r.Method != http.MethodPost && r.Method != http.MethodGet && at < 0 {
			refuse(404, "not_found")
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"pages": f.pages, "limits": map[string]any{"days": 90}})
			return
		case http.MethodDelete:
			f.pages = slices.Delete(f.pages, at, at+1)
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": f.deleted})
			return
		case http.MethodPost:
			at = len(f.pages)
			id := fmt.Sprintf("page-%d", len(f.bodies))
			f.pages = append(f.pages, map[string]any{"id": id, "address": f.URL + "/p/" + id, "views": 0, "createdAt": time.Now()})
		}
		p := f.pages[at]
		if d, ok := body["days"].(float64); ok {
			p["expiresAt"] = time.Now().AddDate(0, 0, int(d))
		}
		if pass, ok := body["passcode"]; ok {
			p["passcode"] = pass != nil
		}
		_ = json.NewEncoder(w).Encode(p)
	}))
	t.Cleanup(f.Close)
	return f
}

func newService(t *testing.T) (*sharedpages.Service, *secrets.Service) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	vault := secrets.NewService(st, "")
	return sharedpages.New(st, vault), vault
}

func connected(t *testing.T) (*sharedpages.Service, *fakeServer) {
	t.Helper()
	srv := newFakeServer(t)
	s, _ := newService(t)
	if err := s.SetServer(t.Context(), protocol.SharedPageServerRequest{Address: srv.URL, Key: key}); err != nil {
		t.Fatal(err)
	}
	return s, srv
}

func visual(page string) sharedpages.Visual {
	return sharedpages.Visual{SessionID: "session-7", ID: "visual-7", Title: "A chart", Page: page, Redact: func(s string) string {
		return strings.ReplaceAll(s, "hunter2-value", protocol.RedactedMarker("DB_PASSWORD"))
	}}
}

func share(v sharedpages.Visual) protocol.SharedPageShareRequest {
	return protocol.SharedPageShareRequest{SessionID: v.SessionID, VisualID: v.ID, Hash: protocol.VisualHash(v.Page), Title: v.Title, Days: 7}
}

func hasCode(err error, code string) bool {
	return errors.Is(err, &protocol.SharedPageError{Code: code})
}

func TestOnlyTheVisualLeaves(t *testing.T) {
	s, srv := connected(t)
	v := visual("<p>hello</p>")
	req := share(v)
	req.Passcode = "correct horse"
	page, err := s.Share(t.Context(), v, req)
	if err != nil || page.VisualID != v.ID || page.Title != "A chart" || !page.Passcode {
		t.Fatalf("page = %+v, %v", page, err)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(srv.bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	html, _ := sent["html"].(string)
	delete(sent, "html")
	if want := map[string]any{"title": "A chart", "days": 7.0, "passcode": "correct horse"}; fmt.Sprint(sent) != fmt.Sprint(want) {
		t.Errorf("beside the page the server got %v, want %v", sent, want)
	}
	if !strings.HasSuffix(html, "<p>hello</p>") || !strings.Contains(html, protocol.VisualLightColors) {
		t.Errorf("html = %s", html)
	}
	if strings.Contains(srv.bodies[0], "session-7") || strings.Contains(srv.bodies[0], "visual-7") {
		t.Errorf("the server got more than the visual: %s", srv.bodies[0])
	}
}

func TestAPersonSeesWhatTheyShare(t *testing.T) {
	s, srv := connected(t)
	v := visual("<p>hello</p>")
	req := share(v)
	v.Page = "<p>something else</p>"
	if _, err := s.Share(t.Context(), v, req); !hasCode(err, protocol.SharedPageErrChanged) {
		t.Errorf("a visual that changed since: %v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	fake := "ghp_" + strings.Repeat("a1B2", 9)
	for text, want := range map[string]protocol.SharedPagePrepared{
		"<p>hunter2-value</p>":                                    {Secrets: []string{"DB_PASSWORD"}},
		"<p>hunter2&#45;value</p>":                                {Secrets: []string{"DB_PASSWORD"}},
		"<p>" + fake + "</p>":                                     {Secrets: []string{protocol.MaskedKey}},
		"<p>[REDACTED:DB_PASSWORD]</p>":                           {},
		"<p>" + home + "/work</p>":                                {Home: true},
		`<img src="https://a.example/x">`:                         {WebPictures: true},
		`<img src='//a.example/x'>`:                               {WebPictures: true},
		`<i style="background:url(https://a.example/x)">`:         {WebPictures: true},
		`<script src="https://cdn.jsdelivr.net/npm/d3"></script>`: {},
		`<img src="data:image/png;base64,AAAA"><a href="//x.y">x`: {},
	} {
		v := visual(text)
		got := s.Prepare(v)
		if !slices.Equal(got.Secrets, want.Secrets) || got.Home != want.Home || got.WebPictures != want.WebPictures || got.Hash != protocol.VisualHash(text) {
			t.Errorf("Prepare(%s) = %+v", text, got)
		}
		req := share(v)
		_, err := s.Share(t.Context(), v, req)
		if want.Sensitive() != hasCode(err, protocol.SharedPageErrSensitive) || !want.Sensitive() && err != nil {
			t.Errorf("Share(%s) = %v", text, err)
		}
		if req.AllowSensitive = true; want.Sensitive() {
			if _, err := s.Share(t.Context(), v, req); err != nil {
				t.Errorf("Share(%s) after a second press = %v", text, err)
			}
		}
	}
	sent := len(srv.bodies)
	req = share(visual("<p>x</p>"))
	req.Title = "about hunter2-value"
	if _, err := s.Share(t.Context(), visual("<p>x</p>"), req); !hasCode(err, protocol.SharedPageErrSensitive) {
		t.Errorf("a secret in the title: %v", err)
	}
	if len(srv.bodies) != sent {
		t.Error("the refused page was sent")
	}
}

// A server that is not updated yet takes requests of twice the largest page, and a page is mostly tags.
func TestAPageOfTheFullSizeFitsIntoItsRequest(t *testing.T) {
	const largest = 4 << 20
	s, srv := connected(t)
	srv.most = 2*largest + 16<<10
	empty := s.Prepare(visual("")).Bytes
	v := visual(strings.Repeat(`<i class="a">x</i>`, (largest-empty)/18))
	if n := s.Prepare(v).Bytes; n > largest || n < largest-100 {
		t.Fatalf("the page has %d bytes", n)
	}
	if _, err := s.Share(t.Context(), v, share(v)); err != nil {
		t.Fatal(err)
	}
	var sent struct{ HTML string }
	if err := json.Unmarshal([]byte(srv.bodies[len(srv.bodies)-1]), &sent); err != nil || !strings.Contains(sent.HTML, v.Page) {
		t.Errorf("the page changed on its way: %v", err)
	}
}

func TestASharedPageIsChangedAndStopped(t *testing.T) {
	s, srv := connected(t)
	v := visual("<p>first</p>")
	first, err := s.Share(t.Context(), v, share(v))
	if err != nil {
		t.Fatal(err)
	}
	next := visual("<p>second</p>")
	next.ID = "visual-8"
	req := share(next)
	req.Update, req.Days = first.ID, 0
	second, err := s.Share(t.Context(), next, req)
	if err != nil || second.Address != first.Address || !second.ExpiresAt.Equal(first.ExpiresAt) || second.VisualID != "visual-8" {
		t.Fatalf("updated = %+v, %v", second, err)
	}

	code := "correct horse"
	if p, err := s.Change(t.Context(), protocol.SharedPageChangeRequest{ID: first.ID, Passcode: &code}); err != nil || !p.Passcode || p.VisualID != "visual-8" {
		t.Errorf("with a passcode = %+v, %v", p, err)
	}
	if p, err := s.Change(t.Context(), protocol.SharedPageChangeRequest{ID: first.ID, Days: 30, Passcode: new("")}); err != nil || p.Passcode || !p.ExpiresAt.After(first.ExpiresAt) {
		t.Errorf("without it = %+v, %v", p, err)
	}
	if last := srv.bodies[len(srv.bodies)-1]; !strings.Contains(last, `"passcode":null`) {
		t.Errorf("sent %s", last)
	}
	for _, bad := range []protocol.SharedPageChangeRequest{{ID: first.ID}, {Days: 3}, {ID: first.ID, Passcode: new("short")}} {
		if _, err := s.Change(t.Context(), bad); !hasCode(err, protocol.SharedPageErrInvalid) {
			t.Errorf("Change(%+v) = %v", bad, err)
		}
	}

	srv.pages[0]["views"] = 12
	list, err := s.List(t.Context())
	if err != nil || len(list.Pages) != 1 || list.Pages[0].Views != 12 || list.Pages[0].Title != "A chart" || list.MaxDays != 90 || list.Server != srv.URL {
		t.Errorf("list = %+v, %v", list, err)
	}

	srv.deleted = false
	if res, err := s.Stop(t.Context(), first.ID); err != nil || !res.Later {
		t.Errorf("stop = %+v, %v", res, err)
	}
	if _, err := s.Stop(t.Context(), first.ID); err != nil {
		t.Errorf("stopping what is gone: %v", err)
	}
	if list, _ := s.List(t.Context()); len(list.Pages) != 0 {
		t.Errorf("list = %+v", list)
	}
}

// TestAPageThatIsNotKeptIsNotShared loses the database while the server makes a page public. The person hears of an error, so the page must not stay public.
func TestAPageThatIsNotKeptIsNotShared(t *testing.T) {
	srv := newFakeServer(t)
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	s := sharedpages.New(st, secrets.NewService(st, ""))
	closing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_ = st.Close()
		}
		srv.Config.Handler.ServeHTTP(w, r)
	}))
	defer closing.Close()
	if err := s.SetServer(t.Context(), protocol.SharedPageServerRequest{Address: closing.URL, Key: key}); err != nil {
		t.Fatal(err)
	}
	v := visual("<p>first</p>")
	if p, err := s.Share(t.Context(), v, share(v)); err == nil || strings.Contains(err.Error(), "public") {
		t.Fatalf("shared without a record: %+v, %v", p, err)
	}
	if len(srv.pages) != 0 {
		t.Errorf("still public: %+v", srv.pages)
	}
}

func TestTheListShowsWhatAnotherComputerShared(t *testing.T) {
	s, srv := connected(t)
	srv.pages = append(srv.pages, map[string]any{"id": "other", "address": srv.URL + "/p/other", "views": 1, "expiresAt": time.Now().Add(time.Hour)})
	list, err := s.List(t.Context())
	if err != nil || len(list.Pages) != 1 || list.Pages[0].ID != "other" || list.Pages[0].Title != "" {
		t.Errorf("list = %+v, %v", list, err)
	}
	if _, err := s.Stop(t.Context(), "other"); err != nil {
		t.Error(err)
	}
}

func TestAServerThatIsAwayLeavesTheList(t *testing.T) {
	s, srv := connected(t)
	v := visual("<p>x</p>")
	page, err := s.Share(t.Context(), v, share(v))
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	list, err := s.List(t.Context())
	if err != nil || list.Problem == nil || list.Problem.Code != protocol.SharedPageErrUnreachable || len(list.Pages) != 1 || list.Pages[0].Address != page.Address {
		t.Errorf("list = %+v, %v", list, err)
	}
	if _, err := s.Stop(t.Context(), page.ID); !hasCode(err, protocol.SharedPageErrUnreachable) {
		t.Errorf("stop = %v", err)
	}
	if list, _ := s.List(t.Context()); len(list.Pages) != 1 {
		t.Error("a page that could not be stopped left the list")
	}
}

func TestRefusalsOfTheServerKeepTheirCodes(t *testing.T) {
	s, srv := connected(t)
	v := visual("<p>x</p>")
	for _, code := range []string{protocol.SharedPageErrTooMany, protocol.SharedPageErrBlocked} {
		srv.fail = strings.TrimPrefix(code, "shared_page_")
		if _, err := s.Share(t.Context(), v, share(v)); !hasCode(err, code) {
			t.Errorf("%s came as %v", code, err)
		}
	}
	if list, _ := s.List(t.Context()); len(list.Pages) != 0 {
		t.Errorf("a refused page is in the list: %+v", list)
	}
}

func TestThePagesServer(t *testing.T) {
	s, vault := newService(t)
	if list, err := s.List(t.Context()); err != nil || list.Server != "" || list.Pages == nil {
		t.Errorf("without a server the list is %+v, %v", list, err)
	}
	v := visual("<p>x</p>")
	if _, err := s.Share(t.Context(), v, share(v)); !hasCode(err, protocol.SharedPageErrNoServer) {
		t.Errorf("sharing without a server: %v", err)
	}
	set := func(address, key string, forget bool) error {
		return s.SetServer(t.Context(), protocol.SharedPageServerRequest{Address: address, Key: key, Forget: forget})
	}
	for _, bad := range []string{"http://pages.example", "https://a@pages.example", "https://pages.example/x", "https://pages.example?x", "ftp://pages.example", "https://"} {
		if err := set(bad, key, false); !hasCode(err, protocol.SharedPageErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	srv := newFakeServer(t)
	if err := set(srv.URL, "wrong", false); !hasCode(err, protocol.SharedPageErrUnauthorized) {
		t.Errorf("a wrong key: %v", err)
	}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>") }))
	defer web.Close()
	if err := set(web.URL, key, false); !hasCode(err, protocol.SharedPageErrNotAServer) {
		t.Errorf("another web site: %v", err)
	}
	asked := false
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked = true }))
	defer away.Close()
	leads := httptest.NewServer(http.RedirectHandler(away.URL, http.StatusTemporaryRedirect))
	defer leads.Close()
	if err := set(leads.URL, key, false); !hasCode(err, protocol.SharedPageErrNotAServer) || asked {
		t.Errorf("a server that sends the key elsewhere: %v, %v", err, asked)
	}

	if err := set(srv.URL+"/", key, false); err != nil {
		t.Fatal(err)
	}
	if got := vault.Redactor("").Redact("the key is " + key); strings.Contains(got, key) {
		t.Errorf("output shows the key: %s", got)
	}
	if err := set(srv.URL, "", false); err != nil {
		t.Errorf("the same server again, without its key: %v", err)
	}
	if _, err := s.Share(t.Context(), v, share(v)); err != nil {
		t.Fatal(err)
	}
	if err := set("", "", false); !hasCode(err, protocol.SharedPageErrInUse) {
		t.Errorf("leaving a server with pages: %v", err)
	}
	if err := set("", "", true); err != nil {
		t.Fatal(err)
	}
	if list, err := s.List(t.Context()); err != nil || list.Server != "" || len(list.Pages) != 0 {
		t.Errorf("list = %+v, %v", list, err)
	}
}

// With the key of somebody else the pages of this computer stay public, out of its reach.
func TestAnotherKeyForTheSameServer(t *testing.T) {
	change := func(s *sharedpages.Service, srv *fakeServer, forget bool) error {
		return s.SetServer(t.Context(), protocol.SharedPageServerRequest{Address: srv.URL, Key: otherKey, Forget: forget})
	}
	shared := func(t *testing.T) (*sharedpages.Service, *fakeServer) {
		s, srv := connected(t)
		v := visual("<p>x</p>")
		if _, err := s.Share(t.Context(), v, share(v)); err != nil {
			t.Fatal(err)
		}
		return s, srv
	}
	t.Run("a page would be lost", func(t *testing.T) {
		s, srv := shared(t)
		if err := change(s, srv, false); !hasCode(err, protocol.SharedPageErrInUse) {
			t.Fatalf("the key changed: %v", err)
		}
		if list, err := s.List(t.Context()); err != nil || len(list.Pages) != 1 {
			t.Errorf("list = %+v, %v", list, err)
		}
		if err := change(s, srv, true); err != nil {
			t.Error(err)
		}
	})
	t.Run("nothing is shared", func(t *testing.T) {
		s, srv := connected(t)
		if err := change(s, srv, false); err != nil {
			t.Error(err)
		}
	})
	t.Run("the new key has the page too", func(t *testing.T) {
		s, srv := shared(t)
		srv.others = srv.pages
		if err := change(s, srv, false); err != nil {
			t.Fatal(err)
		}
		if list, err := s.List(t.Context()); err != nil || len(list.Pages) != 1 || list.Pages[0].Title != "A chart" {
			t.Errorf("list = %+v, %v", list, err)
		}
	})
	t.Run("the page is gone", func(t *testing.T) {
		s, srv := shared(t)
		srv.pages = nil
		if err := change(s, srv, false); err != nil {
			t.Error(err)
		}
	})
	t.Run("the old key was withdrawn", func(t *testing.T) {
		s, srv := shared(t)
		srv.withdrawn = true
		if err := change(s, srv, false); err != nil {
			t.Error(err)
		}
	})
}

// connectedThrough connects a service to a server that has handle before the fake one, and returns its database too.
func connectedThrough(t *testing.T, handle func(w http.ResponseWriter, r *http.Request, next http.Handler)) (*sharedpages.Service, *fakeServer, *store.Store) {
	t.Helper()
	srv := newFakeServer(t)
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handle(w, r, srv.Config.Handler) }))
	t.Cleanup(front.Close)
	s := sharedpages.New(st, secrets.NewService(st, ""))
	if err := s.SetServer(t.Context(), protocol.SharedPageServerRequest{Address: front.URL, Key: key}); err != nil {
		t.Fatal(err)
	}
	return s, srv, st
}

// The server carries out a request whose answer never arrives. Whoever only hears that it does not answer takes the visual for not shared.
func TestALostAnswerSaysThatTheVisualMayBePublic(t *testing.T) {
	carriedOut := func(r *http.Request, next http.Handler) { next.ServeHTTP(httptest.NewRecorder(), r) }
	for name, lose := range map[string]func(w http.ResponseWriter, r *http.Request, next http.Handler){
		"the connection closes": func(_ http.ResponseWriter, r *http.Request, next http.Handler) {
			carriedOut(r, next)
			panic(http.ErrAbortHandler)
		},
		"the answer breaks off": func(w http.ResponseWriter, r *http.Request, next http.Handler) {
			carriedOut(r, next)
			w.Header().Set("Content-Length", "500")
			_, _ = w.Write([]byte("{"))
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		},
		"a gateway gives up": func(w http.ResponseWriter, r *http.Request, next http.Handler) {
			carriedOut(r, next)
			w.WriteHeader(http.StatusGatewayTimeout)
		},
		"the server fails in the middle": func(w http.ResponseWriter, r *http.Request, next http.Handler) {
			carriedOut(r, next)
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"code":"failed","message":"the server could not do that"}}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			losing := true
			s, srv, _ := connectedThrough(t, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
				if losing && (r.Method == http.MethodPost || r.Method == http.MethodPatch) {
					lose(w, r, next)
					return
				}
				next.ServeHTTP(w, r)
			})
			// Somebody else shares with the same key at the same time, and their page has to stay.
			srv.pages = append(srv.pages, map[string]any{"id": "other", "address": srv.URL + "/p/other", "expiresAt": time.Now().Add(time.Hour)})
			v := visual("<p>first</p>")
			_, err := s.Share(t.Context(), v, share(v))
			if !hasCode(err, protocol.SharedPageErrUnconfirmed) || !strings.Contains(err.Error(), "may be public") || !strings.Contains(err.Error(), "kaji pages ls") {
				t.Errorf("a new page: %v", err)
			}
			if list, err := s.List(t.Context()); err != nil || len(list.Pages) != 2 {
				t.Errorf("list = %+v, %v", list, err)
			}
			losing = false
			page, err := s.Share(t.Context(), v, share(v))
			if err != nil {
				t.Fatal(err)
			}
			losing = true
			req := share(v)
			req.Update = page.ID
			if _, err := s.Share(t.Context(), v, req); !hasCode(err, protocol.SharedPageErrUnconfirmed) || !strings.Contains(err.Error(), "may show the new visual") || !strings.Contains(err.Error(), page.ID) {
				t.Errorf("an update: %v", err)
			}
		})
	}
}

// A request that never left cannot have made anything public, and a refusal is an answer.
func TestARequestThatNeverArrivedLeavesNoDoubt(t *testing.T) {
	s, srv := connected(t)
	v := visual("<p>x</p>")
	srv.fail = "too_many_pages"
	if _, err := s.Share(t.Context(), v, share(v)); !hasCode(err, protocol.SharedPageErrTooMany) {
		t.Errorf("a refusal: %v", err)
	}
	srv.Close()
	if _, err := s.Share(t.Context(), v, share(v)); !hasCode(err, protocol.SharedPageErrUnreachable) || strings.Contains(err.Error(), "may be public") {
		t.Errorf("a server that is away: %v", err)
	}
}

// The page shows the new visual at once, whether or not this computer can note it.
func TestAnUpdateThatIsNotNotedSaysWhatThePageShows(t *testing.T) {
	var st *store.Store
	s, srv, st := connectedThrough(t, func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		if r.Method == http.MethodPatch {
			_ = st.Close()
		}
		next.ServeHTTP(w, r)
	})
	v := visual("<p>first</p>")
	page, err := s.Share(t.Context(), v, share(v))
	if err != nil {
		t.Fatal(err)
	}
	req := share(v)
	req.Update = page.ID
	if _, err := s.Share(t.Context(), v, req); err == nil || !strings.Contains(err.Error(), page.Address) || !strings.Contains(err.Error(), "shows the new visual") {
		t.Errorf("err = %v", err)
	}
	if len(srv.pages) != 1 {
		t.Errorf("pages = %+v", srv.pages)
	}
}
