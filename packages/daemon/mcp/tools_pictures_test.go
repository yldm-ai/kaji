//go:build !js

package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/picturemaker"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func testPicture(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var b bytes.Buffer
	err := png.Encode(&b, img)
	if format == "jpeg" {
		b.Reset()
		err = jpeg.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pictureAsk is what a service was asked.
type pictureAsk struct {
	path, key, model, prompt, size, format string
	images                                 [][]byte
}

// pictureServer is a service that answers every request with answer.
func pictureServer(t *testing.T, answer func(http.ResponseWriter)) (*httptest.Server, func() []pictureAsk) {
	t.Helper()
	asks := make(chan pictureAsk, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ask := pictureAsk{path: r.URL.Path, key: r.Header.Get("Authorization")}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
			}
			ask.model, ask.prompt, ask.size, ask.format = r.FormValue("model"), r.FormValue("prompt"), r.FormValue("size"), r.FormValue("response_format")
			for name, files := range r.MultipartForm.File {
				if !strings.HasPrefix(name, "image") {
					t.Errorf("unexpected file %s", name)
				}
				for _, fh := range files {
					f, err := fh.Open()
					if err != nil {
						t.Error(err)
						continue
					}
					data, _ := io.ReadAll(f)
					ask.images = append(ask.images, data)
				}
			}
		} else {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			ask.model, ask.prompt, ask.size, ask.format = body["model"], body["prompt"], body["size"], body["response_format"]
		}
		asks <- ask
		answer(w)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []pictureAsk {
		var out []pictureAsk
		for len(asks) > 0 {
			out = append(out, <-asks)
		}
		return out
	}
}

func sendPicture(data []byte) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"created": 1, "data": []any{map[string]any{"b64_json": base64.StdEncoding.EncodeToString(data)}}})
	}
}

// pictureSession is a session of a daemon whose service for pictures is at address.
func pictureSession(t *testing.T, address, model string) (dir string, try func(args map[string]any) *sdkmcp.CallToolResult) {
	t.Helper()
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{Pictures: protocol.PictureService{URL: address, Model: model}})
	srv.deps.Pictures = func() (picturemaker.Service, error) {
		return picturemaker.Service{URL: address, Model: model, Key: "key-of-the-user"}, nil
	}
	dir = t.TempDir()
	if _, err := srv.st.SaveWorkspace(protocol.Workspace{ID: "ws-pic", Cwd: dir, Title: "Pictures"}); err != nil {
		t.Fatal(err)
	}
	ag, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-pic", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(srv.ToolNames(""), "make_picture") {
		t.Error("make_picture is offered to an outside client")
	}
	cs := connect(t, srv, ag.ID)
	return dir, func(args map[string]any) *sdkmcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "make_picture", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
}

func resultText(res *sdkmcp.CallToolResult) string { return res.Content[0].(*sdkmcp.TextContent).Text }

func TestMakePictureWritesTheFileAndShowsIt(t *testing.T) {
	made := testPicture(t, "png", 1536, 512)
	service, asked := pictureServer(t, sendPicture(made))
	dir, try := pictureSession(t, service.URL+"/v1", "painter-1")

	res := try(map[string]any{"prompt": "A lighthouse at dusk", "path": "assets/lighthouse.jpg", "size": "1536x512"})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	var out makePictureResult
	if err := json.Unmarshal([]byte(resultText(res)), &out); err != nil {
		t.Fatal(err)
	}
	// The service sent a PNG, whatever the agent called the file.
	if out.Path != "assets/lighthouse.png" || out.Width != 1536 || out.Height != 512 || out.Bytes != len(made) {
		t.Fatalf("result %+v", out)
	}
	if kept, err := os.ReadFile(filepath.Join(dir, "assets", "lighthouse.png")); err != nil || !bytes.Equal(kept, made) {
		t.Fatalf("the file is not what the service sent: %v", err)
	}
	shown := res.Content[1].(*sdkmcp.ImageContent)
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(shown.Data)); err != nil || cfg.Width != pictureShownSide {
		t.Fatalf("the agent sees a picture %d wide, %v", cfg.Width, err)
	}
	asks := asked()
	want := pictureAsk{path: "/v1/images/generations", key: "Bearer key-of-the-user", model: "painter-1", prompt: "A lighthouse at dusk", size: "1536x512", format: "b64_json"}
	if len(asks) != 1 || asks[0].path != want.path || asks[0].key != want.key || asks[0].model != want.model || asks[0].prompt != want.prompt || asks[0].size != want.size || asks[0].format != want.format {
		t.Fatalf("asked %+v, want %+v", asks, want)
	}

	// Nobody pays for a picture that has no place.
	if res := try(map[string]any{"prompt": "Another", "path": filepath.Join(dir, "assets", "lighthouse.webp")}); !res.IsError || !strings.Contains(resultText(res), "already there") {
		t.Fatalf("an existing file was not kept: %s", resultText(res))
	}
	for _, p := range []string{"../out.png", filepath.Join(t.TempDir(), "out.png"), "", "."} {
		if res := try(map[string]any{"prompt": "Another", "path": p}); !res.IsError {
			t.Fatalf("%q was accepted", p)
		}
	}
	if asks := asked(); len(asks) != 0 {
		t.Fatalf("the service was asked for a refused picture: %+v", asks)
	}
	if res := try(map[string]any{"prompt": "Another", "path": "assets/lighthouse.png", "overwrite": true}); res.IsError {
		t.Fatal(resultText(res))
	}
}

func TestMakePictureEditsOnlyPicturesOfTheSession(t *testing.T) {
	service, asked := pictureServer(t, sendPicture(testPicture(t, "jpeg", 40, 30)))
	dir, try := pictureSession(t, service.URL, "gpt-image-2")
	first, second := testPicture(t, "png", 20, 20), testPicture(t, "jpeg", 20, 20)
	writeFile(t, filepath.Join(dir, "a.png"), first)
	writeFile(t, filepath.Join(dir, "b.jpg"), second)
	writeFile(t, filepath.Join(dir, "secrets.png"), []byte("TOKEN=abc"))
	outside := filepath.Join(t.TempDir(), "private.png")
	writeFile(t, outside, first)
	if err := os.Symlink(outside, filepath.Join(dir, "link.png")); err != nil {
		t.Skip("no symbolic links here:", err)
	}

	for _, p := range []string{"secrets.png", "link.png", outside, "missing.png"} {
		if res := try(map[string]any{"prompt": "Brighter", "path": "out.png", "images": []string{p}}); !res.IsError {
			t.Fatalf("%s was sent", p)
		}
	}
	if asks := asked(); len(asks) != 0 {
		t.Fatalf("the service was asked: %+v", asks)
	}

	if res := try(map[string]any{"prompt": "Brighter", "path": "out.jpeg", "images": []string{"a.png"}}); res.IsError {
		t.Fatal(resultText(res))
	}
	if _, err := os.Stat(filepath.Join(dir, "out.jpeg")); err != nil {
		t.Fatal(err)
	}
	if res := try(map[string]any{"prompt": "Side by side", "path": "both", "images": []string{"a.png", "b.jpg"}}); res.IsError {
		t.Fatal(resultText(res))
	}
	if _, err := os.Stat(filepath.Join(dir, "both.jpg")); err != nil {
		t.Fatal(err)
	}
	asks := asked()
	if len(asks) != 2 || asks[0].path != "/images/edits" || len(asks[0].images) != 1 || !bytes.Equal(asks[0].images[0], first) || len(asks[1].images) != 2 || !bytes.Equal(asks[1].images[1], second) {
		t.Fatalf("the service got %d requests", len(asks))
	}
	// This model refuses to be told how to send the picture.
	if asks[0].format != "" || asks[0].size != "" || asks[0].prompt != "Brighter" {
		t.Fatalf("asked %+v", asks[0])
	}
}

func TestMakePictureSaysWhyThereIsNone(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	for want, answer := range map[string]func(http.ResponseWriter){
		"answered 401: Incorrect API key provided: …": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"message":"Incorrect API key provided: key-of-the-user","type":"invalid_request_error"}}`)
		},
		"answered 503: Service Unavailable": func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) },
		"another address": func(w http.ResponseWriter) {
			w.Header().Set("Location", other.URL)
			w.WriteHeader(http.StatusTemporaryRedirect)
		},
		"without a picture": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"created":1,"data":[{"url":"https://example.com/a.png"}]}`)
		},
		"no PNG": sendPicture([]byte("<html>")),
	} {
		service, asked := pictureServer(t, answer)
		dir, try := pictureSession(t, service.URL+"/v1", "painter-1")
		res := try(map[string]any{"prompt": "A cat", "path": "cat.png"})
		if !res.IsError || !strings.Contains(resultText(res), want) || strings.Contains(resultText(res), "key-of-the-user") {
			t.Errorf("want %q, got %q", want, resultText(res))
		}
		if n := len(asked()); n != 1 {
			t.Errorf("%s: the service was asked %d times", want, n)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("%s: %s was written", want, entries[0].Name())
		}
	}
	if elsewhere.Load() != 0 {
		t.Error("the prompt went to a server the user did not name")
	}
}

func TestMakePictureNeedsAService(t *testing.T) {
	cfg := protocol.DaemonConfig{}
	srv, am, _ := newTestServer(t, cfg)
	srv.deps.Config = func() protocol.DaemonConfig { return cfg }
	srv.deps.Pictures = func() (picturemaker.Service, error) { return picturemaker.Service{}, nil }
	ag, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	offered := func() bool { return slices.Contains(srv.ToolNames(ag.ID), "make_picture") }
	if offered() {
		t.Fatal("make_picture is offered without a service")
	}
	cfg.Pictures = protocol.PictureService{URL: "http://127.0.0.1:1"}
	if offered() {
		t.Fatal("make_picture is offered without a model")
	}
	cfg.Pictures.Model = "painter-1"
	if !offered() {
		t.Fatal("make_picture is missing once a service is set")
	}
	cfg.DisabledKajiToolGroups = []string{protocol.KajiToolGroupVisuals}
	if offered() {
		t.Fatal("make_picture is offered with visuals switched off")
	}
}
