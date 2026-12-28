package workspace

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// referenceAction is something to do with a file a text refers to. The menu of a link in the text is the platform's own and the one of a reference's button is NSGo's, so both are made from these.
type referenceAction struct {
	id    string
	icon  func() *core.SVG
	label func(*core.Scope) string
	// shown is nil for an action every reference has (tracked).
	shown func() bool
	// named is set for an action that needs only the file's name, as of a deleted one.
	named bool
	run   func()
	// items makes the action a submenu.
	items []referenceAction
}

// referenceActions are the actions of the file link names when one is chosen. They leave out what the host of the workspace cannot do: its files may be on another computer, and a path outside the workspace is not in its file tree.
func referenceActions(cx *core.Scope, app *state.AppState, link func() chatview.Link) []referenceAction {
	inWorkspace := func() bool {
		p := link().Path
		return p != "" && !filepath.IsAbs(filepath.FromSlash(p)) && !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "../")
	}
	absolute := func() string {
		p, root := link().Path, reviewdata.WorkspaceRoot(app)
		switch {
		case !inWorkspace():
			return filepath.FromSlash(p)
		case strings.HasPrefix(root, "/"):
			// The host's own path, whatever this device's look like.
			return path.Join(root, p)
		}
		return filepath.Join(root, filepath.FromSlash(p))
	}
	copied := func(text string) {
		cx.SetClipboard(text)
		app.NotifyInfo(locales.ShellCopied(cx, text))
	}
	var editors []referenceAction
	for _, ed := range app.ExternalEditors {
		if !ed.OpensFiles(false) {
			continue
		}
		editors = append(editors, referenceAction{
			id: "editor-" + ed.ID, icon: lucide.ExternalLink,
			label: func(cx *core.Scope) string { return locales.HeaderOpenInEditor(cx, ed.Label) },
			shown: func() bool { return editorReaches(app, ed) },
			run: func() {
				l, file := link(), absolute()
				var err error
				if t, isSSH, _ := app.ActiveHostLocation(); isSSH {
					err = state.OpenRemoteFileInExternalEditor(ed, t, file, l.Line, l.Column)
				} else {
					err = state.OpenFileInExternalEditor(ed, file, l.Line, l.Column)
				}
				if err != nil {
					app.NotifyError(err.Error())
				}
			},
		})
	}
	return []referenceAction{
		{id: "open", icon: lucide.FileCode, label: locales.DiffOpenInEditor, run: func() { app.OpenFileReference(link()) }},
		{id: "browser", icon: lucide.Globe, label: locales.BrowserOpenFile, shown: func() bool { return state.WebPageFile(link().Path) && inWorkspace() && cx.Env().HasWebView() }, run: func() { app.OpenFileInBrowser(link().Path) }},
		{id: "external", icon: lucide.ExternalLink, label: locales.WorkspaceOpenExternal, items: editors, shown: func() bool {
			if !inWorkspace() {
				return false
			}
			for _, ed := range editors {
				if ed.shown() {
					return true
				}
			}
			return false
		}},
		{id: "reveal", icon: lucide.LocateFixed, label: locales.EditorRevealInFiles, shown: func() bool { return inWorkspace() && !app.SinglePane.Get() }, run: func() {
			app.ExplorerOpen.Set(true)
			app.RevealInExplorer(link().Path)
		}},
		{id: "file-manager", icon: lucide.FolderOpen, label: locales.ExplorerRevealFinder, shown: func() bool { return inWorkspace() && app.FilesOnThisDevice() }, run: func() { app.RevealInFileManager(link().Path) }},
		{id: "copy-path", icon: lucide.Copy, label: locales.ShellCopyFilePath, named: true, run: func() { copied(absolute()) }},
		{id: "copy-reference", icon: lucide.Link, label: locales.ReferenceCopy, named: true, run: func() {
			l := link()
			copied(l.Path + l.Place.String())
		}},
	}
}

// editorReaches reports whether ed can open files of the active host (tracked).
func editorReaches(app *state.AppState, ed state.ExternalEditor) bool {
	_, isSSH, remote := app.ActiveHostLocation()
	return (!remote || isSSH) && ed.OpensFiles(remote)
}

// referenceMenu gives trigger, which stands for the file link names, the menu of referenceActions.
func referenceMenu(app *state.AppState, link func() chatview.Link, trigger core.Node) ui.ContextMenu {
	return ui.ContextMenu{Trigger: trigger, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		return core.Group(referenceItems(cx, referenceActions(cx, app, link)))
	})}}
}

// replyPicture shows a picture a reply refers to. One of a file has the file's menu.
func replyPicture(cx *core.Scope, app *state.AppState, sessionID func() string, img textview.Image) core.Node {
	picture := reviewdata.ReplyImage(cx, app, sessionID(), img)
	if _, file := chatview.ImageSource(img.Src, reviewdata.SessionRoot(app, sessionID())); file == "" {
		return picture
	}
	menu := referenceMenu(app, func() chatview.Link { return reviewdata.ReplyLink(app, sessionID(), img.Src) }, picture)
	// The picture is as wide as what is around it, which is the menu's trigger now.
	menu.Style.Width = core.Pct(100)
	return menu
}

// changedFileMenu gives trigger, which stands for a file of a diff, the menu of referenceActions. there reports whether the workspace still has the file (tracked). Without it only its name can be copied.
func changedFileMenu(app *state.AppState, file func() string, there func() bool, trigger core.Node) ui.ContextMenu {
	link := func() chatview.Link { return chatview.Link{Kind: chatview.LinkFile, Path: app.WorkspacePath(file())} }
	return ui.ContextMenu{Trigger: trigger, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		actions := referenceActions(cx, app, link)
		for i, a := range actions {
			if !a.named {
				actions[i].shown = func() bool { return there() && (a.shown == nil || a.shown()) }
			}
		}
		return core.Group(referenceItems(cx, actions))
	})}}
}

func referenceItems(cx *core.Scope, actions []referenceAction) []core.Node {
	out := make([]core.Node, 0, len(actions))
	for _, a := range actions {
		label := func() string { return a.label(cx) }
		var item core.Node
		if a.items == nil {
			item = motion.MenuItem{TestID: "reference-" + a.id, Icon: a.icon, TextFunc: label, OnSelect: a.run}
		} else {
			item = motion.Submenu{TestID: "reference-" + a.id, Icon: a.icon, Text: label(), Back: label(), Children: referenceItems(cx, a.items)}
		}
		if a.shown != nil {
			shown := item
			item = core.Show{When: a.shown, Then: func(*core.Scope) core.Node { return shown }}
		}
		out = append(out, item)
	}
	return out
}

// ReplyLinkMenu is the menu of a link in what a session says.
func ReplyLinkMenu(cx *core.Scope, app *state.AppState, sessionID func() string) func(string, []core.MenuItem) []core.MenuItem {
	return referenceLinkMenu(cx, app, func(url string) chatview.Link { return reviewdata.ReplyLink(app, sessionID(), url) })
}

// referenceLinkMenu is the menu of a link in a text (textview.View.LinkMenu): referenceActions for a file, as classify tells, and webLinkMenu for the rest. The menu is made as the text renders, which must not depend on what it reads.
func referenceLinkMenu(cx *core.Scope, app *state.AppState, classify func(url string) chatview.Link) func(string, []core.MenuItem) []core.MenuItem {
	web := reviewdata.WebLinkMenu(cx, app)
	return func(url string, items []core.MenuItem) []core.MenuItem {
		return core.Untracked(cx, func() []core.MenuItem {
			l := classify(url)
			if l.Kind != chatview.LinkFile {
				return web(url, items)
			}
			return referencePopup(cx, referenceActions(cx, app, func() chatview.Link { return l }))
		})
	}
}

func referencePopup(cx *core.Scope, actions []referenceAction) []core.MenuItem {
	var out []core.MenuItem
	for _, a := range actions {
		if a.shown != nil && !a.shown() {
			continue
		}
		item := core.MenuItem{Label: a.label(cx), OnSelect: a.run}
		if a.items != nil {
			item.Items = referencePopup(cx, a.items)
		}
		out = append(out, item)
	}
	return out
}
