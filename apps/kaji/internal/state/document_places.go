package state

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// documentPlacesKept bounds the documents whose place is remembered.
const documentPlacesKept = 200

// DocumentPlace is the page a document was left at, counted from 0.
type DocumentPlace struct {
	File string `json:"file"`
	Page int    `json:"page"`
}

// DocumentPlaces remembers on this device where the user stopped in the documents read last, the newest first. One left at its first page is not among them.
type DocumentPlaces struct {
	app   *AppState
	store *core.Persisted[[]DocumentPlace]
	// unsaved are the places not written yet, by file.
	unsaved        map[string]int
	persistPending bool
}

func newDocumentPlaces(cx *core.Scope, s *AppState) *DocumentPlaces {
	return &DocumentPlaces{app: s, store: core.NewPersisted(cx, "kaji.documentPlaces", []DocumentPlace{}, core.PersistOptions{}), unsaved: make(map[string]int)}
}

// File names the document at path in the selected workspace, on the active host.
func (d *DocumentPlaces) File(path string) string {
	cwd := ""
	if ws := d.app.SelectedWorkspace(); ws != nil {
		cwd = ws.Cwd
	}
	return d.app.ActiveHostID.GetUntracked() + ":" + JoinHostPath(cwd, path)
}

// Page is the page the document was left at, 0 for one that is not known.
func (d *DocumentPlaces) Page(file string) int {
	if page, ok := d.unsaved[file]; ok {
		return page
	}
	places := d.store.GetUntracked()
	if i := slices.IndexFunc(places, func(p DocumentPlace) bool { return p.File == file }); i >= 0 {
		return places[i].Page
	}
	return 0
}

// Leave remembers that the document shows page. The pages scrolled past go into one storage write.
func (d *DocumentPlaces) Leave(file string, page int) {
	if d.Page(file) == page {
		return
	}
	d.unsaved[file] = page
	if d.persistPending {
		return
	}
	d.persistPending = true
	time.AfterFunc(draftPersistDelay, func() {
		d.app.Scope.Post(func() {
			d.persistPending = false
			// The other windows of the app keep theirs in the same store.
			if err := d.store.Update(func(places []DocumentPlace) []DocumentPlace { return withDocumentPlaces(places, d.unsaved) }); err == nil {
				clear(d.unsaved)
			}
		})
	})
}

// withDocumentPlaces is places with the changed ones in front.
func withDocumentPlaces(places []DocumentPlace, changed map[string]int) []DocumentPlace {
	var next []DocumentPlace
	for file, page := range changed {
		if page > 0 {
			next = append(next, DocumentPlace{File: file, Page: page})
		}
	}
	for _, p := range places {
		if _, ok := changed[p.File]; !ok {
			next = append(next, p)
		}
	}
	return next[:min(len(next), documentPlacesKept)]
}
