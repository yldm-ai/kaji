package workspace

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fileMentionPause is how long "@" waits for the next letter before it asks the host.
const fileMentionPause = 120 * time.Millisecond

// foundFiles is the host's answer to a query in the workspace at Cwd.
type foundFiles struct {
	Cwd, Query string
	Files      []protocol.FileEntry
}

// fileMentions finds the files that "@" offers in all folders of the workspace. The entries of its top folder are at hand at once, and the host's search adds the rest.
type fileMentions struct {
	app   *state.AppState
	found *core.Signal[foundFiles]
	// cwd and query are what the host was asked last, and seq counts the questions.
	cwd, query string
	seq        int
}

func newFileMentions(cx *core.Scope, app *state.AppState) *fileMentions {
	return &fileMentions{app: app, found: core.NewSignalFunc(cx, foundFiles{}, nil)}
}

// list returns the host's answer to query, or while there is none the entries to choose from until then (tracked): those of the top folder and those found for the query before.
func (m *fileMentions) list(query string) (files, found []protocol.FileEntry) {
	files = m.app.WorkspaceFiles.GetUntracked()
	query = strings.TrimSpace(query)
	have := m.found.Get()
	var cwd string
	m.app.Scope.Untrack(func() {
		if ws := m.app.SelectedWorkspace(); ws != nil {
			cwd = ws.Cwd
		}
	})
	if query == "" || cwd == "" {
		// The list was opened anew, so the next question is asked again and sees files that came since.
		m.cwd, m.query = "", ""
		m.seq++
		return files, nil
	}
	if cwd != m.cwd || query != m.query {
		m.ask(cwd, query)
	} else if have.Cwd == cwd && have.Query == query {
		return files, have.Files
	}
	if have.Cwd != cwd || len(have.Files) == 0 {
		return files, nil
	}
	top := make(map[string]bool, len(files))
	for _, f := range files {
		top[f.Path] = true
	}
	files = files[:len(files):len(files)]
	for _, f := range have.Files {
		if !top[f.Path] {
			files = append(files, f)
		}
	}
	return files, nil
}

// ask has the host search once no further letter came. Without an answer the list keeps what is at hand.
func (m *fileMentions) ask(cwd, query string) {
	m.cwd, m.query = cwd, query
	m.seq++
	seq := m.seq
	time.AfterFunc(fileMentionPause, func() {
		m.app.Scope.Post(func() {
			cl := m.app.Client()
			if seq != m.seq || cl == nil {
				return
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				list, err := cl.SearchFiles(ctx, cwd, query, completionFiles)
				if err != nil {
					return
				}
				m.app.Scope.Post(func() {
					if seq == m.seq {
						m.found.Set(foundFiles{Cwd: cwd, Query: query, Files: append([]protocol.FileEntry{}, list...)})
					}
				})
			}()
		})
	})
}
