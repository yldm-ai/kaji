//go:build !js

package sharedpages

import (
	"strings"
	"testing"
)

func BenchmarkSecretsIn_CleanHTML(b *testing.B) {
	page := "<!doctype html><html><head><title>Metrics</title></head><body>" +
		strings.Repeat("<div class=\"card\"><h3>Latency</h3><p>p50 12ms, p99 48ms across 24 workers</p></div>\n", 100) +
		"</body></html>"
	redact := func(s string) string { return s }
	b.SetBytes(int64(len(page)))
	b.ReportAllocs()
	for b.Loop() {
		if found := secretsIn(page, redact); len(found) != 0 {
			b.Fatalf("found=%v", found)
		}
	}
}

func BenchmarkHasWebPictures_Clean(b *testing.B) {
	page := "<!doctype html><html><head><script src=\"https://cdn.jsdelivr.net/npm/chart.js\"></script></head><body>" +
		strings.Repeat("<div class=\"card\"><p>Inline SVG and CSS metrics table row</p></div>\n", 100) +
		"</body></html>"
	b.SetBytes(int64(len(page)))
	b.ReportAllocs()
	for b.Loop() {
		if hasWebPictures(page) {
			b.Fatal("unexpected external picture")
		}
	}
}

func BenchmarkHasWebPictures_NoURLs(b *testing.B) {
	page := "<!doctype html><html><body>" +
		strings.Repeat("<div class=\"card\"><p>Pure inline HTML dashboard row</p></div>\n", 100) +
		"</body></html>"
	b.SetBytes(int64(len(page)))
	b.ReportAllocs()
	for b.Loop() {
		if hasWebPictures(page) {
			b.Fatal("unexpected external picture")
		}
	}
}

func TestPass18SharedPagesFindParity(t *testing.T) {
	if hasWebPictures(`<div>no urls</div>`) {
		t.Fatal("expected false for no urls")
	}
	if hasWebPictures(`<script src="https://cdn.jsdelivr.net/npm/a.js"></script><script src="https://unpkg.com/b.js"></script>`) {
		t.Fatal("expected false for allowlisted hosts")
	}
	if !hasWebPictures(`<script src="https://cdn.jsdelivr.net/npm/a.js"></script><img src="https://evil.example.com/a.png">`) {
		t.Fatal("expected true for external image")
	}
	if !hasWebPictures(`<img src="https://evil.example.com/a.png&amp;x=1">`) {
		t.Fatal("expected true for entity-encoded external image")
	}
	redact := func(s string) string { return strings.ReplaceAll(s, "super-secret-value", "[REDACTED:MY_KEY]") }
	if got := secretsIn("clean html without entities", redact); len(got) != 0 {
		t.Fatalf("clean secretsIn = %v", got)
	}
	if got := secretsIn("has &#115;uper-secret-value", redact); len(got) != 1 || got[0] != "MY_KEY" {
		t.Fatalf("entity secretsIn = %v", got)
	}

	// Edge cases for hasWebPictures prefilter parity with webPicture regexp.
	cases := []struct {
		name string
		html string
		want bool
	}{
		{"comment_slashes_only", `<p>// not a url</p><p>http://example.com in text</p>`, false},
		{"url_css_external", `<style>.bg { background: URL(  'https://evil.example.com/bg.png' ); }</style>`, true},
		{"url_css_allowlisted", `<style>.bg { background: url(https://cdn.jsdelivr.net/font.woff2); }</style>`, false},
		{"protocol_relative_srcset", `<img SRCSET = " //evil.example.com/img.png 2x">`, true},
		{"poster_after_large_body", strings.Repeat("<div>// comment</div>\n", 200) + `<video poster="http://evil.example.com/p.jpg"></video>`, true},
		{"word_boundary_xsrc", `<div xsrc="https://evil.example.com/a.png"></div>`, false},
		{"unicode_fold_long_s", `<img src="http` + "\u017f" + `://evil.example.com/a.png">`, true},
		{"empty_host_after_slashes", `<img src="https://">`, false},
	}
	for _, tc := range cases {
		if got := hasWebPictures(tc.html); got != tc.want {
			t.Errorf("hasWebPictures(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
