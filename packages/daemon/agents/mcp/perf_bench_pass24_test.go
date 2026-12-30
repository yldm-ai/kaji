//go:build !js

package mcp

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkPass24BuildVisualPage_InlineStyles(b *testing.B) {
	root := b.TempDir()
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html><html><head><style>body{margin:0;font-family:sans-serif}.card{padding:12px;border-radius:8px}</style></head><body>`)
	for i := range 200 {
		fmt.Fprintf(&sb, `<div class="card" style="display:flex;gap:8px;color:#111;background:#fafafa;padding:4px 8px"><span style="font-weight:600;font-size:13px">Row %d</span><span style="color:#666">ok</span></div>`, i)
	}
	sb.WriteString(`</body></html>`)
	src := sb.String()
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		page, err := buildVisualPage(src, root, root)
		if err != nil || len(page.HTML) <= len(src) {
			b.Fatalf("buildVisualPage failed: err=%v len=%d", err, len(page.HTML))
		}
	}
}

func TestPass24CSSFastSkipParity(t *testing.T) {
	root := t.TempDir()
	img := append(append([]byte(nil), pngHeader...), make([]byte, 32)...)
	writeFile(t, root+"/logo.png", img)

	// Plain inline styles with no url/@import/backslash pass cleanly.
	p1, err := buildVisualPage(`<div style="color:red;background:#fff">ok</div>`, root, root)
	if err != nil || p1.Files != 0 {
		t.Fatalf("plain style: files=%d err=%v", p1.Files, err)
	}

	// url(...) in inline style must still inline the local image.
	p2, err := buildVisualPage(`<div style="background:URL(logo.png)">ok</div>`, root, root)
	if err != nil || p2.Files != 1 || !strings.Contains(string(p2.HTML), "data:image/png;base64,") {
		t.Fatalf("url style: files=%d err=%v html=%s", p2.Files, err, string(p2.HTML))
	}

	// Mixed-case url(...) inside a <style> tag with comments must still inline.
	p3, err := buildVisualPage(`<style>/* bg */ body{background:uRl("logo.png")}</style>`, root, root)
	if err != nil || p3.Files != 1 {
		t.Fatalf("style tag url: files=%d err=%v", p3.Files, err)
	}

	// @import of a local file must still be rejected.
	if _, err := buildVisualPage(`<style>@IMPORT "other.css";</style>`, root, root); err == nil {
		t.Fatal("expected @import local css to be rejected")
	}
}
