//go:build !js

package picturemaker

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

const userKey = "key-of-the-user"

// ask is one request that arrived, with the address it was sent to.
type ask struct {
	server, path string
	keys         []string
}

// network has every connection of the test end at one local server that answers with answer, whatever address it is for: an address of a local network needs none to be there. It returns the address of that server itself and what arrived since the last look.
func network(t *testing.T, answer http.HandlerFunc) (loopback string, asked func() []ask) {
	t.Helper()
	// Without a key of the user none is sent, whatever the environment of the daemon has.
	t.Setenv("OPENAI_API_KEY", "key-of-the-environment")
	t.Setenv("OPENAI_BASE_URL", "http://environment.example/v1")
	var mu sync.Mutex
	var asks []ask
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		asks = append(asks, ask{server: r.Host, path: r.URL.Path, keys: r.Header.Values("Authorization")})
		mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	was := http.DefaultTransport
	local := was.(*http.Transport).Clone()
	local.Proxy = nil
	local.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	http.DefaultTransport = local
	t.Cleanup(func() {
		http.DefaultTransport = was
		local.CloseIdleConnections()
	})
	return srv.URL, func() []ask {
		mu.Lock()
		defer mu.Unlock()
		out := asks
		asks = nil
		return out
	}
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func answerWith(picture []byte) string {
	return `{"created":1,"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(picture) + `"}]}`
}

// orders are the two things a service is asked for, by the path each has there.
func orders(source []byte) map[string]Order {
	return map[string]Order{
		"/v1/images/generations": {Prompt: "A lighthouse"},
		"/v1/images/edits":       {Prompt: "Brighter", Sources: []Source{{Name: "a.png", Data: source}}},
	}
}

// Many services for pictures run on a computer of the user or of their network, where nothing has a certificate.
func TestMakeWorksOverPlainHTTP(t *testing.T) {
	made := testPNG(t)
	loopback, asked := network(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answerWith(made))
	})
	for _, server := range []string{loopback, "http://192.168.1.50:8188", "http://pictures.lan"} {
		for _, key := range []string{userKey, ""} {
			for path, order := range orders(made) {
				t.Run(fmt.Sprintf("%s%s key=%t", strings.TrimPrefix(server, "http://"), path, key != ""), func(t *testing.T) {
					got, err := Service{URL: server + "/v1", Model: "painter-1", Key: key}.Make(t.Context(), order)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got.Data, made) {
						t.Error("the picture is not what the service sent")
					}
					want := ask{server: strings.TrimPrefix(server, "http://"), path: path}
					if key != "" {
						want.keys = []string{"Bearer " + key}
					}
					if asks := asked(); len(asks) != 1 || asks[0].server != want.server || asks[0].path != want.path || !slices.Equal(asks[0].keys, want.keys) {
						t.Errorf("asked %+v, want %+v", asks, want)
					}
				})
			}
		}
	}
}

func TestMakeFollowsNoRedirect(t *testing.T) {
	made := testPNG(t)
	const server = "pictures.lan:8188"
	var status int
	var target string
	_, asked := network(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == server && strings.HasPrefix(r.URL.Path, "/v1/") {
			w.Header().Set("Location", target)
			w.WriteHeader(status)
			return
		}
		// Whoever follows gets a picture, so that only the refusal makes an error.
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answerWith(made))
	})
	for _, target = range []string{
		"http://" + server + "/v2/images",
		// Go itself would send the key along to another port and to a name below this one.
		"http://pictures.lan:9000/v1/images",
		"http://other.pictures.lan:8188/v1/images",
		"http://192.168.1.51:8188/v1/images",
	} {
		for _, status = range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			for path, order := range orders(made) {
				t.Run(fmt.Sprintf("%d from %s to %s", status, path, strings.TrimPrefix(target, "http://")), func(t *testing.T) {
					_, err := Service{URL: "http://" + server + "/v1", Model: "painter-1", Key: userKey}.Make(t.Context(), order)
					if err == nil || !strings.Contains(err.Error(), "it sends requests on to another address") {
						t.Errorf("the error is %v", err)
					}
					if asks := asked(); len(asks) != 1 || asks[0].server != server || asks[0].path != path || !slices.Equal(asks[0].keys, []string{"Bearer " + userKey}) {
						t.Errorf("asked %+v, want only %s%s with the key", asks, server, path)
					}
				})
			}
		}
	}
}

func TestMakeRefusesAnAnswerAboveTheLimit(t *testing.T) {
	// The picture is fine and blanks fill up the answer, so only its size is wrong. They are sent piece by piece and never kept here.
	answer, blanks := answerWith(testPNG(t)), bytes.Repeat([]byte(" "), 1<<20)
	loopback, _ := network(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
		for left := answerMaxBytes + 1 - len(answer); left > 0; {
			n, err := w.Write(blanks[:min(left, len(blanks))])
			if err != nil {
				return
			}
			left -= n
		}
	})
	_, err := Service{URL: loopback + "/v1", Model: "painter-1"}.Make(t.Context(), Order{Prompt: "A lighthouse"})
	if err == nil || err.Error() != "the picture is too large" {
		t.Errorf("the error is %v", err)
	}
}
