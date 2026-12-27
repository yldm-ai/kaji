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
