package workspace

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFileMentionsAnswerTheNextLetters(t *testing.T) {
	top := []protocol.FileEntry{{Path: ".env"}, {Path: "handbook.md"}}
	var asked []string
	var answer func(ok bool, paths ...string)
	m := &fileMentions{search: func(q fileQuery, done func([]protocol.FileEntry, bool)) {
		asked = append(asked, q.Cwd+" "+q.Query)
		answer = func(ok bool, paths ...string) {
			var files []protocol.FileEntry
			for _, p := range paths {
				files = append(files, protocol.FileEntry{Path: p})
			}
			done(files, ok)
		}
	}}
	list := func(cwd, query string, want ...string) {
		t.Helper()
		var got []string
		for _, f := range m.list(cwd, query, top) {
			got = append(got, f.Path)
		}
		if want = append([]string{".env", "handbook.md"}, want...); !slices.Equal(got, want) {
			t.Errorf("%q lists %q, want %q", query, got, want)
		}
	}
	list("/w", "")
	list("/w", "h")
	list("/w", "ha")
	list("/w", "han")
	if want := []string{"/w h"}; !slices.Equal(asked, want) {
		t.Fatalf("asked %q, want %q while the first answer is on its way", asked, want)
	}
	// The answer serves the next letter, and the newest query is asked meanwhile.
	answer(true, "handbook.md", "internal/web/handler.go")
	list("/w", "hand", "internal/web/handler.go")
	if want := []string{"/w h", "/w han"}; !slices.Equal(asked, want) {
		t.Fatalf("asked %q, want %q", asked, want)
	}
	// Without an answer the list keeps what it has.
	answer(false)
	list("/w", "handl", "internal/web/handler.go")
	// The letters typed meanwhile are asked also after a question without an answer.
	asked = nil
	list("/w", "handle", "internal/web/handler.go")
	list("/w", "handler", "internal/web/handler.go")
	answer(false)
	if want := []string{"/w handler"}; !slices.Equal(asked, want) {
		t.Fatalf("after a failed question asked %q, want %q", asked, want)
	}
	answer(true, "internal/web/handler.go")
	// Another workspace does not list the files of this one, also not when the answer comes late.
	list("/other", "h")
	answer(true, "internal/web/handler.go")
	list("/other", "ha")
	answer(true, "docs/hosts.md")
	list("/other", "hos", "docs/hosts.md")
	// Opened anew, the list starts without what was found before.
	list("/other", "")
	answer(true, "docs/hosts.md")
	list("/other", "ho")
}
