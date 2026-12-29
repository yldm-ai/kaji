package changelog

import (
	"io/fs"
	"slices"
	"strings"
)

// FragmentDir is the folder in which every pull request leaves the news it brings, in a file of its own.
const FragmentDir = "changelog.d"

// Fragments lists the files of news in fsys by name, without the README that describes them.
func Fragments(fsys fs.FS) ([]string, error) {
	names, err := fs.Glob(fsys, FragmentDir+"/*.md")
	return slices.DeleteFunc(names, func(name string) bool { return name == FragmentDir+"/README.md" }), err
}

// Collect adds the news in the changelog.d of fsys to the newest release of its CHANGELOG.md and returns the document.
func Collect(fsys fs.FS) (string, error) {
	doc, err := fs.ReadFile(fsys, "CHANGELOG.md")
	if err != nil {
		return "", err
	}
	names, err := Fragments(fsys)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return string(doc), nil
	}
	lines := strings.Split(string(doc), "\n")
	start := slices.IndexFunc(lines, func(line string) bool { _, ok := headingMatch(line, 2); return ok })
	if start < 0 {
		return string(doc), nil
	}
	for _, name := range names {
		text, err := fs.ReadFile(fsys, name)
		if err != nil {
			return "", err
		}
		for _, s := range parseFragment(string(text)) {
			lines = addSectionLines(lines, start, s)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// parseFragment reads the "###" headings of a file of news and what stands under each. Text above the first one belongs to no heading and comes back as a section without a title.
func parseFragment(text string) []Section {
	releases := Parse("## fragment\n" + text)
	if len(releases) == 0 {
		return nil
	}
	r := releases[0]
	if r.Highlights == "" {
		return r.Sections
	}
	return append([]Section{{Body: r.Highlights}}, r.Sections...)
}

// addSectionLines puts the entries of s at the end of the section of the same title in the newest release starting at start, or in a new one at the end of that release.
func addSectionLines(lines []string, start int, s Section) []string {
	if s.Body == "" {
		return lines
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
	return slices.Insert(lines, end, add...)
}
