package state

import (
	"net/url"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
)

// ServedElsewhere reports whether rawURL is a page the connected computer serves to itself while the app runs on another device, where the same address would lead to that device's own servers.
func (s *AppState) ServedElsewhere(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && loopbackName(u.Hostname()) && s.forwardHost() != ""
}

// OpenWebLink opens a link that a session, a document or a terminal shows: in the system's browser, or in Kaji's when only that reaches the computer the link is from. A sign-in that returns to a program on that computer asks first (SignInLink).
func (s *AppState) OpenWebLink(rawURL string) {
	if s.ServedElsewhere(rawURL) {
		s.OpenInBrowserTab(rawURL)
		return
	}
	if link, ok := s.signInLink(rawURL); ok {
		s.SignInLink.Set(&link)
		return
	}
	s.Scope.OpenURL(rawURL, nil)
}

// OpensInSystem reports whether a tab shows a page that the system's browser can load too (tracked).
func (b *BrowserState) OpensInSystem(id string) bool {
	for _, t := range b.Tabs.Get() {
		if t.ID == id {
			return !t.Away && t.SourceURL != "" && t.URL != "about:blank"
		}
	}
	return false
}

// OpenInSystem opens a tab's page in the system's browser. A page that only the connected computer reaches goes there through the tab's forward, which ends with the tab.
func (b *BrowserState) OpenInSystem(id string) {
	t, ok := b.Tab(id)
	if !ok || !core.Untracked(b.app.Scope, func() bool { return b.OpensInSystem(id) }) {
		return
	}
	if src, _ := b.source(id, t.Profile, t.URL); src != "" {
		b.app.Scope.OpenURL(src, nil)
	}
}

// OpenInBrowserTab shows rawURL in Kaji's browser without taking the page of another tab away: in the tab that shows it already, in a blank one, or in a new one.
func (s *AppState) OpenInBrowserTab(rawURL string) {
	b, ws := s.Browser, s.SelectedWorkspaceID.GetUntracked()
	same := func(t BrowserTab) bool { return strings.TrimSuffix(t.URL, "/") == strings.TrimSuffix(rawURL, "/") }
	blank := func(t BrowserTab) bool { return t.SourceURL == "" && (t.URL == "" || t.URL == "about:blank") }
	for _, fits := range []func(BrowserTab) bool{same, blank} {
		for _, t := range b.Tabs.GetUntracked() {
			if t.WorkspaceID == ws && !t.BySession && fits(t) {
				b.Activate(ws, t.ID)
				s.OpenURLInBrowser(rawURL)
				return
			}
		}
	}
	if ws != "" {
		b.OpenTab(ws, rawURL, true, false)
	}
	s.BrowserURL.Set(rawURL)
	s.ActiveNav.Set(NavWorkspace)
	s.ShowPane(PaneBrowser)
	s.revealTool()
}

// OpenWindow gives a page's request for a new window a tab beside the page's. One the user did not cause waits for them to open it, as browsers hold back pop-ups.
func (b *BrowserState) OpenWindow(id string, req core.WebWindowRequest) {
	tab, ok := b.Tab(id)
	u, err := url.Parse(req.URL)
	if !ok || err != nil {
		return
	}
	switch u.Scheme {
	case "http", "https":
	case "mailto", "tel":
		if req.UserInitiated {
			b.app.Scope.OpenURL(req.URL, nil)
		}
		return
	default:
		return
	}
	address := b.PageURL(id, req.URL)
	open := func() {
		b.OpenTabIn(tab.Profile, tab.WorkspaceID, address, b.Active.GetUntracked()[tab.WorkspaceID] == id, tab.BySession)
	}
	if req.UserInitiated {
		open()
		return
	}
	cx := b.app.Scope
	b.app.Toasts.Show(ui.ToastContent{ID: "browser-window-" + id, Title: locales.BrowserWindowHeld(cx, BrowserURLLabel(cx, address)), Action: locales.ShellOpen(cx), OnAction: open})
}

// OpenURLInBrowser switches to the workspace's embedded Browser pane and loads url in the tab it shows, or in a new one. The pane itself is only there while it shows, so it cannot notice the address by itself.
func (s *AppState) OpenURLInBrowser(rawURL string) {
	if rawURL == "" {
		return
	}
	s.BrowserURL.Set(rawURL)
	if ws := s.SelectedWorkspaceID.GetUntracked(); ws != "" {
		if tab, ok := s.Browser.Tab(s.Browser.Active.GetUntracked()[ws]); ok {
			s.Browser.Navigate(tab.ID, rawURL)
		} else {
			s.Browser.OpenTab(ws, rawURL, true, false)
		}
	}
	s.ActiveNav.Set(NavWorkspace)
	s.ShowPane(PaneBrowser)
	s.revealTool()
}
