//go:build !js

// Package sharedpages makes visuals public on a pages server (apps/pages) when a person asks for it, and keeps the list of what is shared from this daemon.
package sharedpages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// serverKey names the sealed address and key of the pages server.
	serverKey = "shared_pages/server"
	// maskName stands for the key wherever output would show it.
	maskName = "SHARED_PAGES_KEY"
)

// Visual is a visual of a session, as the daemon has it on disk.
type Visual struct {
	SessionID, ID, Title, Page string
	// Redact masks the saved secrets of the session's workspace.
	Redact func(string) string
}

// Service shares visuals.
type Service struct {
	st    *store.Store
	vault *secrets.Service
	// mu lets one change of the server or of a page finish before the next begins.
	mu sync.Mutex
}

// New returns the service, with the key of its server masked in all output.
func New(st *store.Store, vault *secrets.Service) *Service {
	s := &Service{st: st, vault: vault}
	if srv, err := s.server(); err == nil {
		vault.Mask(maskName, srv.Key)
	}
	return s
}

var errNoServer = &protocol.SharedPageError{Code: protocol.SharedPageErrNoServer, Message: "no pages server is set up; add one in the settings or with kaji pages server"}

func (s *Service) server() (server, error) {
	text, ok, err := s.vault.GetInternal(serverKey)
	if err != nil {
		return server{}, err
	}
	var srv server
	if ok {
		if err := jsonv2.Unmarshal([]byte(text), &srv, sharedPagesJSONOpts); err != nil {
			return server{}, err
		}
	}
	if srv.Address == "" {
		return server{}, errNoServer
	}
	return srv, nil
}

// SetServer makes the daemon share on another server, after it has answered to the key.
func (s *Service) SetServer(ctx context.Context, req protocol.SharedPageServerRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.server()
	if err != nil && !errors.Is(err, errNoServer) && strings.TrimSpace(req.Key) == "" && strings.TrimSpace(req.Address) != "" {
		return err
	}
	var next server
	var reached remoteList
	if strings.TrimSpace(req.Address) != "" {
		if next.Address, err = serverAddress(req.Address); err != nil {
			return err
		}
		if next.Key = strings.TrimSpace(req.Key); next.Key == "" && next.Address == old.Address {
			next.Key = old.Key
		}
		if reached, err = next.list(ctx); err != nil {
			return err
		}
	}
	if old.Address != "" && old != next {
		if !req.Forget {
			pages, err := s.st.ListSharedPages()
			if err == nil && old.Address == next.Address {
				pages, err = lost(ctx, pages, old, reached)
			}
			if err != nil {
				return err
			}
			if slices.ContainsFunc(pages, func(p store.SharedPageRow) bool { return p.ExpiresAt.After(time.Now()) }) {
				return &protocol.SharedPageError{Code: protocol.SharedPageErrInUse, Message: "pages are still shared on " + old.Address + ", and can no longer be stopped from here without its key"}
			}
		}
		if old.Address != next.Address {
			if err := s.st.ClearSharedPages(); err != nil {
				return err
			}
		}
	}
	if next.Address == "" {
		err = s.vault.DeleteInternal(serverKey)
	} else {
		var b []byte
		if b, err = jsonv2.Marshal(next, sharedPagesJSONOpts); err == nil {
			err = s.vault.SetInternal(serverKey, string(b))
		}
	}
	if err == nil {
		s.vault.Mask(maskName, next.Key)
	}
	return err
}

// lost are the pages that the key of old still reaches and that are not among those another key for the same server reaches. A server deletes the pages of a key that it no longer takes.
func lost(ctx context.Context, pages []store.SharedPageRow, old server, reached remoteList) ([]store.SharedPageRow, error) {
	before, err := old.list(ctx)
	if errors.Is(err, &protocol.SharedPageError{Code: protocol.SharedPageErrUnauthorized}) {
		return nil, nil
	}
	has := func(l remoteList, id string) bool {
		return slices.ContainsFunc(l.Pages, func(p remotePage) bool { return p.ID == id })
	}
	return slices.DeleteFunc(pages, func(p store.SharedPageRow) bool { return !has(before, p.ID) || has(reached, p.ID) }), err
}

// List returns what is shared. A server that does not answer is no error: the daemon knows its own pages, and a person has to see that they are still there.
func (s *Service) List(ctx context.Context) (protocol.SharedPageList, error) {
	out := protocol.SharedPageList{Pages: []protocol.SharedPage{}}
	srv, err := s.server()
	if errors.Is(err, errNoServer) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Server = srv.Address
	started := time.Now()
	remote, err := srv.list(ctx)
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	rows, rowsErr := s.st.ListSharedPages()
	if rowsErr != nil {
		return out, rowsErr
	}
	if err != nil {
		problem, ok := errors.AsType[*protocol.SharedPageError](err)
		if !ok {
			return out, err
		}
		out.Problem = problem
		for _, r := range rows {
			if r.ExpiresAt.After(started) {
				out.Pages = append(out.Pages, protocol.SharedPage{ID: r.ID, Address: r.Address, Title: r.Title, SessionID: r.SessionID, VisualID: r.VisualID, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt})
			}
		}
		return out, nil
	}
	out.MaxDays = remote.Limits.Days
	known := make(map[string]store.SharedPageRow, len(rows))
	for _, r := range rows {
		known[r.ID] = r
	}
	for _, p := range remote.Pages {
		out.Pages = append(out.Pages, shared(p, known[p.ID]))
		delete(known, p.ID)
	}
	for id, r := range known {
		// One that was shared since the question may not be in the answer.
		if r.CreatedAt.Before(started.Add(-time.Minute)) {
			if err := s.st.DeleteSharedPage(id); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

func shared(p remotePage, r store.SharedPageRow) protocol.SharedPage {
	return protocol.SharedPage{
		ID: p.ID, Address: p.Address, Title: r.Title, SessionID: r.SessionID, VisualID: r.VisualID,
		Views: p.Views, Passcode: p.Passcode, Removed: p.Removed, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, ExpiresAt: p.ExpiresAt,
	}
}

// publicPage is what of a visual goes out, in Kaji's own colours.
func publicPage(v Visual) string {
	return protocol.VisualAlone(v.Page, protocol.VisualLightColors, protocol.VisualDarkColors, protocol.VisualFrameLinks)
}

// Prepare says what would leave the computer.
func (s *Service) Prepare(v Visual) protocol.SharedPagePrepared {
	return protocol.SharedPagePrepared{
		Title:       v.Title,
		Bytes:       len(publicPage(v)),
		Hash:        protocol.VisualHash(v.Page),
		Secrets:     secretsIn(v.Page+"\n"+v.Title, v.Redact),
		Home:        namesHome(v.Page),
		WebPictures: hasWebPictures(v.Page),
	}
}

// Share makes the visual public, or puts it at the address of a page that is shared already.
func (s *Service) Share(ctx context.Context, v Visual, req protocol.SharedPageShareRequest) (protocol.SharedPage, error) {
	title := strings.TrimSpace(req.Title)
	switch {
	case req.Hash != protocol.VisualHash(v.Page):
		return protocol.SharedPage{}, &protocol.SharedPageError{Code: protocol.SharedPageErrChanged, Message: "the visual is not the one you saw any more; look at it again and share it then"}
	case title == "" || len(utf16.Encode([]rune(title))) > protocol.MaxSharedPageTitle:
		return protocol.SharedPage{}, invalid("a shared page needs a title of at most 200 letters")
	case req.Days < 0 || req.Days == 0 && req.Update == "":
		return protocol.SharedPage{}, invalid("a shared page needs the number of days it is shared for")
	}
	// The title is the person's own words by now, so it is looked at again.
	v.Title = title
	if !req.AllowSensitive && s.Prepare(v).Sensitive() {
		return protocol.SharedPage{}, &protocol.SharedPageError{Code: protocol.SharedPageErrSensitive, Message: "the visual looks like it holds something secret"}
	}
	passcode, err := passcodeJSON(req.Passcode)
	if err != nil {
		return protocol.SharedPage{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, err := s.server()
	if err != nil {
		return protocol.SharedPage{}, err
	}
	method, path := http.MethodPost, "/v1/pages"
	if req.Update != "" {
		method, path = http.MethodPatch, pagePath(req.Update)
	}
	var p remotePage
	if err := srv.call(ctx, method, path, upload{Title: title, HTML: publicPage(v), Days: req.Days, Passcode: passcode}, &p); err != nil {
		if lost, ok := errors.AsType[unanswered](err); ok {
			// The server names a page itself and says neither its title nor who shared it, so a page that is new in its list may be of another computer with the same key. Only the person can tell.
			after := "The visual may be public all the same: kaji pages ls shows what is shared, and kaji pages stop ends it"
			if req.Update != "" {
				after = "The page may show the new visual all the same: share it there again to be sure, or end it with kaji pages stop " + req.Update
			}
			return protocol.SharedPage{}, &protocol.SharedPageError{Code: protocol.SharedPageErrUnconfirmed, Message: lost.Message + ". " + after}
		}
		return protocol.SharedPage{}, err
	}
	row := store.SharedPageRow{ID: p.ID, Address: p.Address, Title: title, SessionID: v.SessionID, VisualID: v.ID, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt}
	if err := s.st.SaveSharedPage(row); err != nil {
		if req.Update != "" {
			// What the page showed before is gone from the server, so this cannot be taken back.
			return protocol.SharedPage{}, fmt.Errorf("the page at %s shows the new visual now, but this computer could not note that: %w", p.Address, err)
		}
		// Whoever gets an error takes the page for not shared, and another try would share a second one.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if stopErr := srv.call(ctx, http.MethodDelete, pagePath(p.ID), nil, &struct{}{}); stopErr != nil {
			return protocol.SharedPage{}, fmt.Errorf("the page is public at %s, but this computer could not note that: %w", p.Address, err)
		}
		return protocol.SharedPage{}, err
	}
	return shared(p, row), nil
}

// Change sets how long a page is shared from now on, or its passcode.
func (s *Service) Change(ctx context.Context, req protocol.SharedPageChangeRequest) (protocol.SharedPage, error) {
	body := upload{Days: req.Days}
	if req.Passcode != nil {
		body.Passcode = json.RawMessage("null")
		if *req.Passcode != "" {
			var err error
			if body.Passcode, err = passcodeJSON(*req.Passcode); err != nil {
				return protocol.SharedPage{}, err
			}
		}
	}
	if req.ID == "" || req.Days < 0 || body.Days == 0 && body.Passcode == nil {
		return protocol.SharedPage{}, invalid("nothing to change")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, err := s.server()
	if err != nil {
		return protocol.SharedPage{}, err
	}
	var p remotePage
	if err := srv.call(ctx, http.MethodPatch, pagePath(req.ID), body, &p); err != nil {
		return protocol.SharedPage{}, err
	}
	rows, err := s.st.ListSharedPages()
	if err != nil {
		return protocol.SharedPage{}, err
	}
	i := slices.IndexFunc(rows, func(r store.SharedPageRow) bool { return r.ID == p.ID })
	if i < 0 {
		return shared(p, store.SharedPageRow{}), nil
	}
	rows[i].ExpiresAt = p.ExpiresAt
	return shared(p, rows[i]), s.st.SaveSharedPage(rows[i])
}

// Stop deletes a page from the server. A page that is gone there already is stopped as well.
func (s *Service) Stop(ctx context.Context, id string) (protocol.SharedPageStopResponse, error) {
	var out protocol.SharedPageStopResponse
	if id == "" {
		return out, invalid("no page is named")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, err := s.server()
	if err != nil {
		return out, err
	}
	var answer struct {
		Deleted bool `json:"deleted"`
	}
	switch err := srv.call(ctx, http.MethodDelete, pagePath(id), nil, &answer); {
	case errors.Is(err, &protocol.SharedPageError{Code: protocol.SharedPageErrNotFound}):
	case err != nil:
		return out, err
	default:
		out.Later = !answer.Deleted
	}
	return out, s.st.DeleteSharedPage(id)
}

func passcodeJSON(passcode string) (json.RawMessage, error) {
	if passcode == "" {
		return nil, nil
	}
	if n := len(utf16.Encode([]rune(passcode))); n < protocol.MinSharedPagePasscode || n > 128 {
		return nil, invalid("a passcode has 8 to 128 letters")
	}
	return jsonv2.Marshal(passcode, sharedPagesJSONOpts)
}

func invalid(message string) error {
	return &protocol.SharedPageError{Code: protocol.SharedPageErrInvalid, Message: message}
}
