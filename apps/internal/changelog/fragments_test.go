package changelog

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestCollectAddsTheNewsToTheNewestRelease(t *testing.T) {
	const doc = "# Changelog\n\n## 0.2.0 - 2026-12-25\n\n- Highlight\n\n### Chat\n\n- Old\n\n### Phone\n\n- Call\n\n## 0.1.0\n\n### Chat\n\n- First\n"
	got, err := Collect(fstest.MapFS{
		"CHANGELOG.md":          {Data: []byte(doc)},
		"changelog.d/README.md": {Data: []byte("### Chat\n\n- An example\n")},
		"changelog.d/b.md":      {Data: []byte("### Phone\n\n- Swipe\n\n### Browser\n- Tabs\n")},
		"changelog.d/a.md":      {Data: []byte("### Chat\n\n- New\n- Newer\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = "# Changelog\n\n## 0.2.0 - 2026-12-25\n\n- Highlight\n\n### Chat\n\n- Old\n- New\n- Newer\n\n### Phone\n\n- Call\n- Swipe\n\n### Browser\n\n- Tabs\n\n## 0.1.0\n\n### Chat\n\n- First\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestCollectParityWithReferenceOnEmbedded(t *testing.T) {
	// Reference implementation matching the original line-by-line slices.Insert behavior.
	refCollect := func() string {
		doc, err := files.ReadFile("CHANGELOG.md")
		if err != nil {
			t.Fatal(err)
		}
		names, err := Fragments(files)
		if err != nil {
			t.Fatal(err)
		}
		if len(names) == 0 {
			return string(doc)
		}
		lines := strings.Split(string(doc), "\n")
		start := slices.IndexFunc(lines, func(line string) bool { _, ok := headingMatch(line, 2); return ok })
		if start < 0 {
			return string(doc)
		}
		for _, name := range names {
			text, err := files.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range parseFragment(string(text)) {
				if s.Body == "" {
					continue
				}
				end := len(lines)
				if n := slices.IndexFunc(lines[start+1:], func(line string) bool { _, ok := headingMatch(line, 2); return ok }); n >= 0 {
					end = start + 1 + n
				}
				add := []string{s.Body}
				at := slices.IndexFunc(lines[start:end], func(line string) bool {
					title, ok := headingMatch(line, 3)
					return ok && strings.TrimSpace(title) == s.Title
				})
				if at >= 0 {
					at += start
					if n := slices.IndexFunc(lines[at+1:end], func(line string) bool { _, ok := headingMatch(line, 3); return ok }); n >= 0 {
						end = at + 1 + n
					}
				} else {
					add = []string{"", "### " + s.Title, "", s.Body}
				}
				for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
					end--
				}
				lines = slices.Insert(lines, end, add...)
			}
		}
		return strings.Join(lines, "\n")
	}
	want := refCollect()
	got, err := Collect(files)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("Collect(files) differs from reference (got %d bytes, want %d bytes)", len(got), len(want))
	}
}

// A misspelt heading would show as a group of its own in the app.
func TestFragmentsUseAHeadingOfTheChangelog(t *testing.T) {
	doc, err := files.ReadFile("CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, r := range Parse(string(doc)) {
		// A section that was just begun has no headings yet, so its news go by those of the one before.
		if len(r.Sections) > 0 {
			for _, s := range r.Sections {
				titles = append(titles, s.Title)
			}
			break
		}
	}
	names, err := Fragments(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		text, err := files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sections := parseFragment(string(text))
		if len(sections) == 0 {
			t.Errorf("%s has no news", name)
		}
		for _, s := range sections {
			if !slices.Contains(titles, s.Title) {
				t.Errorf("%s: the heading %q is none of %q", name, s.Title, titles)
			}
			for line := range strings.SplitSeq(s.Body, "\n") {
				if line != "" && !strings.HasPrefix(line, "- ") {
					t.Errorf("%s: %q is not an entry of a list", name, line)
				}
			}
		}
	}
}
