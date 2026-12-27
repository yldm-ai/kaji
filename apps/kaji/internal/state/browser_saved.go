package state

import (
	"net/url"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// savedTabsMax is how many tabs come back after a restart, over all workspaces. The ones opened last stay.
const savedTabsMax = 100

// savedTab is a browser tab as it is kept on this device between two runs of the app.
type savedTab struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspace"`
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Profile     string `json:"profile,omitempty"`
	// HostID is the computer the page came from through a forward.
	HostID string `json:"host,omitempty"`
	// Folder is the workspace folder of a page that is a file.
	Folder    string `json:"folder,omitempty"`
	ViewportW int    `json:"width,omitempty"`
	ViewportH int    `json:"height,omitempty"`
	BySession bool   `json:"bySession,omitempty"`
	// Shown says that the tab was the one its workspace showed.
	Shown bool `json:"shown,omitempty"`
}

func newSavedTabs(cx *core.Scope) *core.Persisted[[]savedTab] {
	return core.NewPersisted(cx, "kaji.browserTabs", []savedTab{}, core.PersistOptions{})
}

// tabsToSave are the tabs that show a web page, without those of archived workspaces. A name and password in an address are not written to the disk.
func tabsToSave(tabs []BrowserTab, shown, folders map[string]string, workspaces []protocol.Workspace) []savedTab {
	if len(tabs) == 0 {
		return nil
	}
	var archivedWS map[string]struct{}
	for i := range workspaces {
		if workspaces[i].Archived {
			if archivedWS == nil {
				archivedWS = make(map[string]struct{}, 8)
			}
			archivedWS[workspaces[i].ID] = struct{}{}
		}
	}
	out := make([]savedTab, 0, len(tabs))
	for i := range tabs {
		t := &tabs[i]
		if archivedWS != nil {
			if _, arch := archivedWS[t.WorkspaceID]; arch {
				continue
			}
		}
		u, err := url.Parse(t.URL)
		if err != nil || (u.Host == "" || u.Scheme != "http" && u.Scheme != "https") && (u.Scheme != "file" || folders[t.ID] == "") {
			continue
		}
		page, folder := t.URL, ""
		if u.Scheme == "file" {
			folder = folders[t.ID]
		}
		if u.User != nil {
			u.User = nil
			page = u.String()
		}
		out = append(out, savedTab{ID: t.ID, WorkspaceID: t.WorkspaceID, URL: page, Title: t.Title, Profile: t.Profile, HostID: t.HostID, Folder: folder, ViewportW: t.ViewportW, ViewportH: t.ViewportH, BySession: t.BySession, Shown: shown[t.WorkspaceID] == t.ID})
	}
	return out[max(0, len(out)-savedTabsMax):]
}

// keepTabs writes the tabs down whenever one opens, closes or goes to another page. Those of a further window end with it.
func (b *BrowserState) keepTabs(cx *core.Scope) {
	if b.app.opts.FurtherWindow {
		return
	}
	cx.Effect(func() {
		tabs := b.Tabs.Get()
		if len(tabs) == 0 {
			// Avoid subscribing to Workspaces and Active when no browser tabs exist.
			cx.Untrack(func() {
				if len(b.saved.GetUntracked()) > 0 {
					_ = b.saved.Set([]savedTab{})
				}
			})
			return
		}
		shown, workspaces := b.Active.Get(), b.app.Workspaces.Get()
		cx.Untrack(func() {
			// When the device cannot store them, the tabs only do not come back.
			if next := tabsToSave(tabs, shown, b.folders, workspaces); !slices.Equal(next, b.saved.GetUntracked()) {
				_ = b.saved.Set(next)
			}
		})
	})
}

// restoreTabs brings back the tabs of the last run. A page loads once its tab is shown or a session uses it; one of another computer waits until the app is connected to it.
func (b *BrowserState) restoreTabs() {
	saved := b.saved.GetUntracked()
	if len(saved) == 0 || b.app.opts.FurtherWindow {
		return
	}
	profiles := b.profiles.GetUntracked()
	tabs, shown, now := make([]BrowserTab, 0, len(saved)), map[string]string{}, b.app.Scope.Now()
	for _, t := range saved {
		if OwnProfile(t.Profile) && !slices.ContainsFunc(profiles, func(p BrowserProfile) bool { return p.ID == t.Profile && !p.Leaving }) {
			continue
		}
		b.seq++
		tab := BrowserTab{ID: t.ID, WorkspaceID: t.WorkspaceID, Seq: b.seq, SourceURL: t.URL, URL: t.URL, Title: t.Title, Profile: t.Profile, HostID: t.HostID, ViewportW: t.ViewportW, ViewportH: t.ViewportH, BySession: t.BySession}
		if t.Folder != "" {
			b.folders[t.ID] = t.Folder
		}
		switch {
		case t.HostID != "":
			tab.SourceURL, tab.Away = "", true
		case t.Folder != "":
			if u, err := url.Parse(t.URL); err == nil {
				tab.SourceURL, _ = b.fileSource(t.ID, "", u)
			}
		}
		tabs = append(tabs, tab)
		if t.Shown || shown[t.WorkspaceID] == "" {
			shown[t.WorkspaceID] = t.ID
		}
		b.rest.seen[t.ID] = now
	}
	b.Tabs.Set(tabs)
	b.Active.Set(shown)
}
