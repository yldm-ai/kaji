package changelog

import (
	"strings"
	"testing"
)

func TestParseReleasesAndSections(t *testing.T) {
	doc := "# Changelog\n\nIntro\n\n## [v1.2.0](https://example.com) - 2026-11-30\n\n- Big thing\n\n### Added\n\n- A\n\n```md\n## not a release\n```\n\n### Fixed\n- B\n\n## 1.1.0 (2026-10-01)\n\n### Added\n- C\n"
	got := Parse(doc)
	if len(got) != 2 {
		t.Fatalf("want 2 releases, got %d: %+v", len(got), got)
	}
	r := got[0]
	if r.Version != "1.2.0" || r.Date != "2026-11-30" || r.Highlights != "- Big thing" {
		t.Fatalf("release heading parsed wrong: %+v", r)
	}
	if len(r.Sections) != 2 || r.Sections[0].Title != "Added" || r.Sections[1].Body != "- B" {
		t.Fatalf("sections wrong: %+v", r.Sections)
	}
	if want := "- A\n\n```md\n## not a release\n```"; r.Sections[0].Body != want {
		t.Fatalf("fenced heading must stay text: %q", r.Sections[0].Body)
	}
	if got[1].Version != "1.1.0" || got[1].Date != "2026-10-01" {
		t.Fatalf("second release wrong: %+v", got[1])
	}
}

func TestEmbeddedChangelogHasALatestRelease(t *testing.T) {
	if Latest() == "" {
		t.Fatal("embedded changelog has no release")
	}
}

// A merge that keeps both sides of a conflict easily leaves a sentence in twice, and people read this text in the app.
func TestEmbeddedChangelogSaysNothingTwice(t *testing.T) {
	for _, r := range Releases() {
		seen := map[string]bool{}
		text := r.Highlights
		for _, s := range r.Sections {
			text += "\n" + s.Body
		}
		for line := range strings.SplitSeq(text, "\n") {
			if !strings.HasPrefix(line, "- ") {
				continue
			}
			if seen[line] {
				t.Errorf("%s says twice: %s", r.Version, line)
			}
			seen[line] = true
		}
	}
}

// The app opens the newest release by itself after an update: a few highlights, and the rest under headings that are folded.
func TestNewestReleaseStaysReadable(t *testing.T) {
	r := Releases()[0]
	if n := (Section{Body: r.Highlights}).Entries(); n > 8 {
		t.Errorf("%s has %d highlights, want at most 8: a new line goes under its heading", r.Version, n)
	}
	seen := map[string]bool{}
	for _, s := range r.Sections {
		if seen[s.Title] || s.Entries() == 0 {
			t.Errorf("the heading %q of %s stands twice or has nothing under it", s.Title, r.Version)
		}
		seen[s.Title] = true
	}
}

func TestNewerThan(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.1.0", "", true},
		{"0.2.0", "0.1.9", true},
		{"0.10.0", "0.9.0", true},
		{"0.1.0", "0.1.0", false},
		{"0.1.0", "0.2.0", false},
		{"0.1.0.1", "0.1.0", true},
		{"0.1.0.10", "0.1.0.9", true},
		{"0.1.1.0", "0.1.0.9", true},
		{"1.0", "1.0.0", false},
	}
	for _, c := range cases {
		if got := NewerThan(c.a, c.b); got != c.want {
			t.Errorf("NewerThan(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestPass21HeadingAndFenceHelpersParityWithRegexp(t *testing.T) {
	for _, line := range []string{
		"```", "```go", "  ~~~md", "\t````", "``not", "  ~~", "plain text", "", "   ",
	} {
		m := fenceOpen().FindStringSubmatch(line)
		got := matchFenceOpen(line)
		want := ""
		if m != nil {
			want = m[1]
		}
		if got != want {
			t.Errorf("matchFenceOpen(%q) = %q, regexp = %q", line, got, want)
		}
	}
	for _, h := range []string{
		"1.2.0 - 2026-11-30",
		"1.2.0 – 2026-11-30",
		"1.2.0 — 2026-11-30",
		"a - - b",
		"1.2.0 -",
		"1.2.0-rc.1",
		"1.2.0\t-\t2026-11-30",
		"1.2.0 (2026-11-30)",
		"1.2.0(2026-11-30)",
		"1.2.0 ()",
		"1.2.0 (a) (b)",
		"(2026-11-30)",
		"Unreleased",
	} {
		dm := dashedDate().FindStringSubmatch(h)
		gl, gr, gok := splitDashedDate(h)
		if gok != (dm != nil) || (gok && (gl != dm[1] || gr != strings.TrimSpace(dm[2]))) {
			t.Errorf("splitDashedDate(%q) = (%q,%q,%v), regexp = %v", h, gl, gr, gok, dm)
		}
		pm := parenDate().FindStringSubmatch(h)
		pl, pr, pok := splitParenDate(h)
		if pok != (pm != nil) || (pok && (pl != pm[1] || pr != strings.TrimSpace(pm[2]))) {
			t.Errorf("splitParenDate(%q) = (%q,%q,%v), regexp = %v", h, pl, pr, pok, pm)
		}
	}
}
