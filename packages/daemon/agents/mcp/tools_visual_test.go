//go:build !js

package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
	xhtml "golang.org/x/net/html"
)

// pngHeader is enough of a PNG for content sniffing.
var pngHeader = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildVisualPageInjectsCSPAndStripsNavigation(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name, src, before string
	}{
		{"head", `<!doctype html><html><head><title>t</title></head><body>x</body></html>`, `<!doctype html><html><head>`},
		{"html only", `<!DOCTYPE html><html lang="en"><body>x</body></html>`, `<!DOCTYPE html><html lang="en">`},
		{"doctype only", `<!DOCTYPE html><p>x</p>`, `<!DOCTYPE html>`},
		{"fragment", `<div>x</div>`, ``},
		{"comment and whitespace", "<!-- c -->\n<html>\n<head>", "<!-- c -->\n<html>\n<head>"},
		{"script before head", `<html><script>fetch("https://evil.example")</script><head></head>`, `<html>`},
		{"content before head", `<img src="https://x.example/a.png" onerror="fetch('https://evil.example')"><head></head>`, ``},
		{"control character in the head's name", "<head\x01><title>t</title>", ``},
		{"vertical tab in the head's name", "<!DOCTYPE html><html><head\v>x", `<!DOCTYPE html><html>`},
		{"zero byte in the head's name", "<html><head\x00>x", `<html>`},
		{"control character in the root's name", "<html\x1f><head>x", ``},
		{"form feed after the name", "<html\f><head\f>x", "<html\f><head\f>"},
		{"text before doctype", `x<!DOCTYPE html><head></head>`, ``},
	}
	for _, tc := range cases {
		page, err := buildVisualPage(tc.src, root, root)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got := string(page.HTML)
		if !strings.HasPrefix(got, tc.before+visualCSPMeta) {
			t.Fatalf("%s: CSP not injected after %q:\n%s", tc.name, tc.before, got)
		}
		if strings.Count(got, "Content-Security-Policy") != 1 {
			t.Fatalf("%s: expected one CSP meta:\n%s", tc.name, got)
		}
	}

	page, err := buildVisualPage(`<html><head><base href="https://evil.example/"><meta http-equiv="Refresh" content="0;url=https://evil.example"><meta charset="utf-8"></head><body><script>if (a < b) document.write("<base href=x>")</script></body></html>`, root, root)
	if err != nil {
		t.Fatal(err)
	}
	got := string(page.HTML)
	if strings.Contains(got, `<base href="https`) || strings.Contains(strings.ToLower(got), "refresh") {
		t.Fatalf("base or refresh kept:\n%s", got)
	}
	if !strings.Contains(got, `<meta charset="utf-8">`) || !strings.Contains(got, `if (a < b) document.write("<base href=x>")`) {
		t.Fatalf("unrelated markup or script text changed:\n%s", got)
	}
	if !strings.Contains(protocol.VisualCSP, "connect-src 'none'") || !strings.Contains(protocol.VisualCSP, "default-src 'none'") {
		t.Fatalf("CSP lost its network lock: %s", protocol.VisualCSP)
	}

	if _, err := buildVisualPage("   ", root, root); err == nil {
		t.Fatal("empty html accepted")
	}
}

// policyFirst reports whether the policy is in the head of a parsed page and nothing but the root and the head stands before it.
func policyFirst(t *testing.T, page []byte) bool {
	t.Helper()
	doc, err := xhtml.Parse(bytes.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	for n := range doc.Descendants() {
		if n.Type != xhtml.ElementNode || n.Data == "html" || n.Data == "head" {
			continue
		}
		return n.Data == "meta" && n.Parent.Data == "head" && slices.Contains(n.Attr, xhtml.Attribute{Key: "http-equiv", Val: "Content-Security-Policy"})
	}
	return false
}

func TestPolicyIsTheFirstOfThePage(t *testing.T) {
	root := t.TempDir()
	starts := []string{"", "<!doctype html>", "<!doctype html><html lang=en>", "\n<html>\t", "<html><!-- c -->"}
	middles := []string{
		"", " \t\r\n\f", "\u00a0", "\u0085", "\v", "\u2028", "&nbsp;", "x", "\x00",
		"<!-- a -- b -->", "<!-->", "<!--->", "<!--a--!>", "<!--<!-->", "<!x>", "<?x>", "</ x>", "<![CDATA[ > ]]>",
		"</p>", "</head>", "<p>", "<title>t</title>", "<style>p{}</style>", "<svg>\"</svg>", "<body>",
	}
	heads := []string{
		"<head>", "<HEAD lang=en>", "<head/>", "<head =\">", "<head a/=\">", "<head a=\">\">", "<head a='>'>", "<head a=>", "<head a=b\">", "<head \"\">", "<header>", "<head\x01>", "",
	}
	for _, start := range starts {
		for _, middle := range middles {
			for _, head := range heads {
				src := start + middle + head + `<script>a</script>--><script>b</script>"><p>x</p>`
				page, err := buildVisualPage(src, root, root)
				if err != nil {
					t.Errorf("%q: %v", src, err)
				} else if !policyFirst(t, page.HTML) {
					t.Errorf("the policy is not the first of %q", page.HTML)
				}
			}
		}
	}
}

func TestBuildVisualPageInlinesWorkspaceImages(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "sub")
	writeFile(t, filepath.Join(cwd, "chart.png"), pngHeader)
	writeFile(t, filepath.Join(root, "img", "logo one.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	abs := filepath.Join(cwd, "chart.png")

	src := `<img src="chart.png"><img src="../img/logo%20one.svg?v=1"/><img src="file://` + filepath.ToSlash(abs) + `"><img src="https://example.com/a.png"><img src="data:image/png;base64,AAAA">`
	page, err := buildVisualPage(src, root, cwd)
	if err != nil {
		t.Fatal(err)
	}
	got := string(page.HTML)
	if page.Files != 3 {
		t.Fatalf("inlined %d images, want 3:\n%s", page.Files, got)
	}
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngHeader)
	if strings.Count(got, png) != 2 || !strings.Contains(got, "data:image/svg+xml;base64,") {
		t.Fatalf("local images not inlined:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.com/a.png"`) || !strings.Contains(got, `src="data:image/png;base64,AAAA"`) {
		t.Fatalf("remote or data images rewritten:\n%s", got)
	}
}

// What a page refers to in the workspace would stay empty in a conversation, which has no such address.
func TestVisualTakesInWhatItShows(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "sub")
	files := map[string][]byte{
		"sub/chart.png": pngHeader, "sub/a,b.png": pngHeader, "sub/bell.mp3": []byte("\xff\xfbsound"),
		"sub/clip.webm": []byte("\x1a\x45\xdf\xa3clip"), "fonts/Text.woff2": []byte("wOF2font"),
	}
	for name, data := range files {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), data)
	}
	uri := func(kind, name string) string {
		return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(files[name])
	}
	png := uri("image/png", "sub/chart.png")
	font := `src:url("` + uri("font/woff2", "fonts/Text.woff2") + `") format("woff2")`
	for src, want := range map[string]string{
		`<style>@font-face{font-family:T;src:url(../fonts/Text.woff2) format("woff2")}a::before{content:"url(x.png)"}</style>`: `<style>@font-face{font-family:T;` + font + `}a::before{content:"url(x.png)"}</style>`,
		`<style>p{background:URL( 'chart.png' ) no-repeat,url(https://x.example/b.png)}/* url(gone.png) */</style>`:            `<style>p{background:url("` + png + `") no-repeat,url(https://x.example/b.png)}/* url(gone.png) */</style>`,
		`<div style="background:url(chart.png)">`:                                               `<div style="background:url(&#34;` + png + `&#34;)">`,
		`<img srcset="chart.png, a%2Cb.png 2x,https://x.example/c.png 3x" src="chart.png">`:     `<img srcset="` + png + `, ` + png + ` 2x, https://x.example/c.png 3x" src="` + png + `">`,
		`<video poster="chart.png" src="clip.webm"></video>`:                                    `<video poster="` + png + `" src="` + uri("video/webm", "sub/clip.webm") + `"></video>`,
		`<audio><source src="bell.mp3"></audio>`:                                                `<audio><source src="` + uri("audio/mpeg", "sub/bell.mp3") + `"></audio>`,
		`<svg><image href="chart.png"/><rect fill="url(#g)" style="fill:url(#g)"/></svg>`:       `<svg><image href="` + png + `"/><rect fill="url(#g)" style="fill:url(#g)"/></svg>`,
		`<svg><text>5" wide</text><image href="chart.png"/></svg><p>x</p>`:                      `<svg><text>5" wide</text><image href="` + png + `"/></svg><p>x</p>`,
		`<img/src=chart.png><meta/http-equiv=refresh content=0><base/href=x>`:                   `<img src="` + png + `">`,
		`<style>p{background:url(`:                                                              `<style>p{background:url(`,
		`<script>x="url(gone.png)"</script><a href="gone.html">y</a><link rel=icon href=i.png>`: `<script>x="url(gone.png)"</script><a href="gone.html">y</a><link rel=icon href=i.png>`,
	} {
		page, err := buildVisualPage(src, root, cwd)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if got := strings.TrimPrefix(string(page.HTML), visualCSPMeta); got != want {
			t.Errorf("%s became\n%s\nwant\n%s", src, got, want)
		}
	}
}

// A file that does not come along is named with the reason, whatever refers to it.
func TestVisualSaysWhichFileItRefuses(t *testing.T) {
	parent := t.TempDir()
	root, group := filepath.Join(parent, "ws"), filepath.Join(parent, "ws", "group")
	writeFile(t, filepath.Join(parent, "secret.png"), pngHeader)
	writeFile(t, filepath.Join(group, "shared.png"), pngHeader)
	writeFile(t, filepath.Join(root, "notes.txt"), []byte("plain text"))
	writeFile(t, filepath.Join(root, "ok.png"), pngHeader)
	for link, to := range map[string]string{"out.png": filepath.Join(parent, "secret.png"), "in.png": filepath.Join(group, "shared.png")} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Skip(err)
		}
	}
	refs := []string{`<style>p{background:url(%s)}</style>`, `<p style="background:url('%s')">`, `<img srcset="ok.png 1x, %s 2x">`, `<video poster="%s">`, `<audio src="%s">`, `<svg><image xlink:href="%s"/></svg>`}
	for file, why := range map[string]string{
		"../secret.png": "outside the workspace", "out.png": "outside the workspace", "group/shared.png": "group of bots", "in.png": "group of bots",
		"notes.txt": "cannot be shown", "gone.png": "no such file", "group": "",
	} {
		for _, ref := range refs {
			_, err := buildVisualPage(strings.ReplaceAll(ref, "%s", file), root, root, group)
			if err == nil || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), why) {
				t.Errorf("%s in %s: %v", file, ref, err)
			}
		}
	}
	for src, why := range map[string]string{
		`<script src="chart.js"></script>`: "<script>", `<link rel="stylesheet" href="page.css">`: "<style>", `<style>@import "page.css";</style>`: "<style>",
		`<iframe src="part.html"></iframe>`: "into the page", `<style>p{background:url("a\20 b.png")}</style>`: "backslash",
	} {
		if _, err := buildVisualPage(src, root, root); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", src, err)
		}
	}
	if _, err := buildVisualPage(`<script src="https://cdn.jsdelivr.net/npm/d3"></script><style>@import url(https://x.example/a.css);</style>`, root, root); err != nil {
		t.Error(err)
	}
}

func TestBuildVisualPageRejectsEscapesAndLimits(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "ws")
	writeFile(t, filepath.Join(parent, "secret.png"), pngHeader)
	writeFile(t, filepath.Join(root, "notes.txt"), []byte("plain text"))
	writeFile(t, filepath.Join(root, "ok.png"), pngHeader)
	if err := os.Symlink(filepath.Join(parent, "secret.png"), filepath.Join(root, "link.png")); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		`<img src="../secret.png">`,
		`<img src="` + filepath.Join(parent, "secret.png") + `">`,
		`<img src="link.png">`,
		`<img src="notes.txt">`,
		`<img src="missing.png">`,
	} {
		if _, err := buildVisualPage(src, root, root); err == nil {
			t.Fatalf("%s accepted", src)
		}
	}

	if _, err := buildVisualPage(strings.Repeat(`<img src="ok.png">`, visualMaxFiles+1), root, root); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("image count cap not enforced: %v", err)
	}
	writeFile(t, filepath.Join(root, "big.png"), append(append([]byte(nil), pngHeader...), bytes.Repeat([]byte{0}, visualMaxFileBytes)...))
	if _, err := buildVisualPage(`<img src="big.png">`, root, root); err == nil {
		t.Fatal("image byte cap not enforced")
	}
	if _, err := buildVisualPage("<p>"+strings.Repeat("x", visualMaxBytes)+"</p>", root, root); err == nil {
		t.Fatal("page size cap not enforced")
	}
}

func TestRenderVisualTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	if _, err := srv.st.SaveWorkspace(protocol.Workspace{ID: "ws-vis", Cwd: dir, Title: "Visuals"}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "chart.png"), pngHeader)
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-vis", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(srv.ToolNames(""), "render_visual") {
		t.Fatal("render_visual offered to an external client")
	}
	cs := connect(t, srv, lead.ID)

	var out renderVisualResult
	call(t, cs, "render_visual", map[string]any{"title": "Latency", "html": `<html><head></head><body><img src="chart.png"></body></html>`, "height": 2000}, &out)
	if out.VisualID == "" || out.Path != protocol.VisualPath(out.VisualID) || out.Files != 1 {
		t.Fatalf("result: %+v", out)
	}
	stored, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(out.Path)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stored), visualCSPMeta) || !strings.Contains(string(stored), "data:image/png;base64,") {
		t.Fatalf("stored page: %s", stored)
	}
	if ignore, err := os.ReadFile(filepath.Join(dir, ".kaji", "visuals", ".gitignore")); err != nil || string(ignore) != "*\n" {
		t.Fatalf("visuals dir not ignored: %q %v", ignore, err)
	}

	rows, _, _, err := srv.st.FetchTimeline(lead.ID, 0, 50, false)
	if err != nil {
		t.Fatal(err)
	}
	var item *protocol.TimelineItem
	for i := range rows {
		if rows[i].Item.Type == protocol.TimelineVisual {
			item = &rows[i].Item
		}
	}
	if item == nil || item.VisualID != out.VisualID || item.Title != "Latency" || item.VisualHeight != protocol.VisualMaxHeight {
		t.Fatalf("visual timeline item: %+v", item)
	}

	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "render_visual", Arguments: map[string]any{"title": "Leak", "html": `<img src="/etc/hosts">`}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("a visual reading outside the workspace was accepted")
	}
	res, err = cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "render_visual", Arguments: map[string]any{"title": " ", "html": "<p>x</p>"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("an untitled visual was accepted")
	}

	if !slices.Contains(srv.ToolNames(lead.ID), "render_visual") {
		t.Fatal("render_visual missing for a session")
	}
	srv.deps.Config = func() protocol.DaemonConfig {
		return protocol.DaemonConfig{DisabledKajiToolGroups: []string{protocol.KajiToolGroupVisuals}}
	}
	if slices.Contains(srv.ToolNames(lead.ID), "render_visual") {
		t.Fatal("render_visual offered with the visuals group disabled")
	}
}

// What a group of bots shares came from its chat, and no visual shows it elsewhere.
func TestVisualToolKeepsGroupFilesOut(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	if _, err := srv.st.SaveWorkspace(protocol.Workspace{ID: "ws-vis", Cwd: dir, Title: "Visuals"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.st.SaveBotGroup(protocol.BotGroup{ID: "g1", Name: "Team", Dir: filepath.Join(dir, "team")}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "team", "shared.png"), pngHeader)
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-vis", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, lead.ID)
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "render_visual", Arguments: map[string]any{"title": "Team", "html": `<p style="background:url(team/shared.png)">x</p>`}})
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := json.Marshal(res.Content); !res.IsError || !strings.Contains(string(text), "group of bots") {
		t.Fatalf("answer: %s", text)
	}
}

// A corrected visual stands alone: the wrong one leaves the chat here and in the apps that watch it.
func TestVisualReplacesAnEarlierOne(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	if _, err := srv.st.SaveWorkspace(protocol.Workspace{ID: "ws-vis", Cwd: dir, Title: "Visuals"}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, title := range []string{"Lead", "Other"} {
		snap, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-vis", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Title: title}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, snap.ID)
	}
	shown := func(sessionID string) (titles []string) {
		res, err := am.FetchTimeline(protocol.FetchTimelineRequest{SessionID: sessionID, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range res.Rows {
			if row.Item.Type == protocol.TimelineVisual && !row.Retired {
				titles = append(titles, row.Item.Title)
			}
		}
		return titles
	}
	cs := connect(t, srv, ids[0])
	var wrong, other, right renderVisualResult
	call(t, cs, "render_visual", map[string]any{"title": "Wrong", "html": "<p>1</p>"}, &wrong)
	call(t, connect(t, srv, ids[1]), "render_visual", map[string]any{"title": "Other", "html": "<p>2</p>"}, &other)
	if got := shown(ids[0]); !slices.Equal(got, []string{"Wrong"}) {
		t.Fatalf("shown first: %v", got)
	}

	retired := make(chan int64, 8)
	defer am.Subscribe("visuals", session.Listener{OnStreamEvent: func(ev protocol.SessionStreamEvent) {
		if ev.Row != nil && ev.Row.Retired && ev.Row.Item.VisualID == wrong.VisualID {
			retired <- ev.Row.Sequence
		}
	}})()
	call(t, cs, "render_visual", map[string]any{"title": "Right", "html": "<p>3</p>", "replaces": wrong.VisualID}, &right)
	if got := shown(ids[0]); !slices.Equal(got, []string{"Right"}) {
		t.Fatalf("shown after the correction: %v", got)
	}
	select {
	case <-retired:
	case <-time.After(5 * time.Second):
		t.Fatal("no app heard that the wrong visual left")
	}
	// A fork of the session may still show the old page.
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(wrong.Path))); err != nil {
		t.Fatal(err)
	}

	// One that is replaced already, one of another chat and one that never was: nothing is shown and no page is left.
	for _, id := range []string{wrong.VisualID, other.VisualID, "nope"} {
		res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "render_visual", Arguments: map[string]any{"title": "Again", "html": "<p>4</p>", "replaces": id}})
		if err != nil {
			t.Fatal(err)
		}
		if text, _ := json.Marshal(res.Content); !res.IsError || !strings.Contains(string(text), "shows no visual") {
			t.Fatalf("replaces %q: %s", id, text)
		}
	}
	if got := shown(ids[0]); !slices.Equal(got, []string{"Right"}) {
		t.Fatalf("shown at the end: %v", got)
	}
	if got := shown(ids[1]); !slices.Equal(got, []string{"Other"}) {
		t.Fatalf("shown in the other chat: %v", got)
	}
	if pages, _ := filepath.Glob(filepath.Join(dir, ".kaji", "visuals", "*.html")); len(pages) != 3 {
		t.Fatalf("pages: %v", pages)
	}
}
