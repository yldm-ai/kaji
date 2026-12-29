package state

import (
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OpenPaths opens files and folders of this computer that come from outside the app: from the file manager, the app's icon, `kaji open`, the command line or a drop. A folder shows its workspace, and one that no workspace has gets one, with its project. A file opens in the innermost workspace that contains it, wherever links lead; one outside every workspace stays closed until its folder is added. Nothing of a path is given to another computer, which may have something else there.
func (s *AppState) OpenPaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	if !core.Untracked(s.Scope, s.FilesOnThisDevice) {
		s.NotifyError(locales.OpenPathElsewhere(s.Scope, filepath.Base(paths[0]), core.Untracked(s.Scope, s.ActiveHostName)))
		return
	}
	selected := s.SelectedWorkspaceID.GetUntracked()
	go func() {
		cl := s.WaitClient(15 * time.Second)
		if cl == nil {
			s.Scope.Post(func() { s.NotifyError(locales.DaemonNotConnected(s.Scope)) })
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		workspaces, err := cl.ListWorkspaces(ctx, false)
		var projects []protocol.Project
		if err == nil {
			projects, err = cl.ListProjects(ctx)
		}
		// Of several workspaces with one folder the one on screen takes the file.
		if i := slices.IndexFunc(workspaces, func(w protocol.Workspace) bool { return w.ID == selected }); i > 0 {
			workspaces[0], workspaces[i] = workspaces[i], workspaces[0]
		}
		targets := make([]openTarget, 0, len(paths))
		if err == nil {
			for _, p := range paths {
				t := findOpenTarget(p, workspaces, projects)
				if !slices.ContainsFunc(targets, func(o openTarget) bool { return o.path == t.path }) {
					targets = append(targets, t)
				}
			}
		}
		s.Scope.Post(func() {
			switch {
			case err != nil:
				s.NotifyError(err.Error())
			case s.Client() != cl || !core.Untracked(s.Scope, s.FilesOnThisDevice):
				// Another computer was chosen meanwhile.
			default:
				for _, t := range targets {
					s.openTarget(t)
				}
			}
		})
	}()
}

// OpenDropped opens the files and folders of a drop as OpenPaths does.
func (s *AppState) OpenDropped(uris []string) {
	var paths []string
	for _, uri := range uris {
		if p, err := droppedPath(uri, runtime.GOOS == "windows"); err != nil {
			s.NotifyError(path.Base(uri) + ": " + plainFileError(err))
		} else if p != "" {
			paths = append(paths, p)
		}
	}
	s.OpenPaths(paths)
}

// openTarget is where a path leads.
type openTarget struct {
	// path has no links left in it. It is as it came when it leads nowhere, for err's reason.
	path string
	err  error
	// workspace is the one that shows the folder or contains the file, nil for none.
	workspace *protocol.Workspace
	// file is a file's path in its workspace, empty for a folder.
	file string
	// folder is what to add when there is no workspace: the folder itself or the one a file is in, as its project names it if it has one.
	folder string
	isFile bool
}

func (s *AppState) openTarget(t openTarget) {
	add := func() {
		// The offer of a notice may be taken after another computer was chosen.
		if core.Untracked(s.Scope, s.FilesOnThisDevice) {
			s.CreateWorkspace(protocol.CreateWorkspaceRequest{Cwd: t.folder})
		}
	}
	switch {
	case t.err != nil:
		s.NotifyError(filepath.Base(t.path) + ": " + plainFileError(t.err))
	case t.workspace != nil:
		s.upsertWorkspace(*t.workspace)
		s.SelectWorkspace(t.workspace.ID)
		if t.isFile {
			s.OpenFile(t.file)
		}
	case t.isFile:
		s.Toasts.Show(ui.ToastContent{Title: locales.RepositoryNoWorkspace(s.Scope, filepath.Base(t.path)), Action: locales.ShellAddProject(s.Scope), OnAction: add})
	default:
		add()
	}
}

// findOpenTarget looks up where raw leads among the workspaces and projects of this computer.
func findOpenTarget(raw string, workspaces []protocol.Workspace, projects []protocol.Project) openTarget {
	real, err := filepath.EvalSymlinks(raw)
	if err == nil {
		real, err = filepath.Abs(real)
	}
	if err != nil {
		return openTarget{path: raw, err: err}
	}
	info, err := os.Stat(real)
	if err == nil && !info.IsDir() && !info.Mode().IsRegular() {
		err = fs.ErrInvalid
	}
	if err != nil {
		return openTarget{path: raw, err: err}
	}
	t := openTarget{path: real, folder: real, isFile: !info.IsDir()}
	if t.isFile {
		t.folder = filepath.Dir(real)
	}

	roots := make([]os.FileInfo, len(workspaces))
	for i, w := range workspaces {
		if !w.Archived {
			roots[i], _ = os.Stat(w.Cwd)
		}
	}
	// The folder a workspace has may be written in another way, so the folders are compared and not their names.
	for dir := t.folder; ; dir = filepath.Dir(dir) {
		at, err := os.Stat(dir)
		if err == nil {
			if i := slices.IndexFunc(roots, func(root os.FileInfo) bool { return root != nil && os.SameFile(root, at) }); i >= 0 {
				t.workspace = &workspaces[i]
				if t.isFile {
					rel, _ := filepath.Rel(dir, real)
					t.file = filepath.ToSlash(rel)
				}
				return t
			}
		}
		if !t.isFile || dir == filepath.Dir(dir) {
			break
		}
	}
	if i := slices.IndexFunc(projects, func(p protocol.Project) bool { return sameFolder(p.Path, t.folder) }); i >= 0 {
		t.folder = projects[i].Path
	}
	return t
}
