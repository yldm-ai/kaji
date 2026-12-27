package workspace

import (
	"context"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fileMentionAsk is how many files the host is asked for. More than the list shows, as the next letters are looked up among them.
const fileMentionAsk = 200

// fileQuery is a query in the workspace at Cwd.
type fileQuery struct{ Cwd, Query string }

// fileMentions finds the files that "@" offers in all folders of the workspace. The list takes its rows once for each query and cannot wait for the host, so a query is answered from the top folder and from what the host found for the letters before it, and is itself put to the host for the letters that follow.
type fileMentions struct {
	// search asks the host off the UI goroutine and calls done on it, with false when no answer came.
	search func(q fileQuery, done func(files []protocol.FileEntry, ok bool))
	// want is the newest query. One question is on its way at a time, and then the newest query is asked.
	want   fileQuery
	asking bool
	// cwd and found are the host's latest answer.
	cwd   string
	found []protocol.FileEntry
}

func newFileMentions(app *state.AppState) *fileMentions {
	return &fileMentions{search: func(q fileQuery, done func([]protocol.FileEntry, bool)) {
		cl := app.Client()
		if cl == nil {
			done(nil, false)
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			files, err := cl.SearchFiles(ctx, q.Cwd, q.Query, fileMentionAsk)
			app.Scope.Post(func() { done(files, err == nil) })
		}()
	}}
}

// list returns the files to look query up in: top, the entries of the top folder of the workspace at cwd, and what the host found last.
func (m *fileMentions) list(cwd, query string, top []protocol.FileEntry) []protocol.FileEntry {
	query = strings.TrimSpace(query)
	if query == "" || cwd == "" {
		// The list was opened anew, so files that are gone since do not stay.
		m.want, m.found = fileQuery{}, nil
		return top
	}
	m.want = fileQuery{cwd, query}
	files := top
	if m.cwd == cwd && len(m.found) > 0 {
		have := make(map[string]bool, len(top))
		for _, f := range top {
			have[f.Path] = true
		}
		files = top[:len(top):len(top)]
		for _, f := range m.found {
			if !have[f.Path] {
				files = append(files, f)
			}
		}
	}
	m.ask()
	return files
}

func (m *fileMentions) ask() {
	q := m.want
	if m.asking || q.Query == "" {
		return
	}
	m.asking = true
	m.search(q, func(files []protocol.FileEntry, ok bool) {
		m.asking = false
		if !ok {
			return
		}
		if m.want.Cwd == q.Cwd {
			m.cwd, m.found = q.Cwd, files
		}
		if m.want != q {
			m.ask()
		}
	})
}
