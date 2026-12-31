//go:build !js

package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const secretText = "outside-secret"

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
}

// testRepo is a repository with a committed file and an ignored node_modules, and a worktree beside it that links to the shared node_modules.
func testRepo(t *testing.T) (repo, worktree string) {
	t.Helper()
	base := t.TempDir()
	repo, worktree = filepath.Join(base, "repo"), filepath.Join(base, "worktree")
	writeTestFile(t, filepath.Join(repo, "main.txt"), "inside\n")
	writeTestFile(t, filepath.Join(repo, ".gitignore"), "node_modules\n")
	writeTestFile(t, filepath.Join(repo, "node_modules", "pkg", "index.js"), "shared\n")
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "first")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "side", worktree)
	symlink(t, filepath.Join(repo, "node_modules"), filepath.Join(worktree, "node_modules"))
	return repo, worktree
}

type readTest struct {
	d             *Daemon
	owner, viewer *client.Client
	repo          string
	outside       string
}

// newReadTest starts a daemon with one registered project, a directory outside it and links to that directory inside the project.
func newReadTest(t *testing.T) (context.Context, readTest) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	d := startTestDaemon(t, t.TempDir())
	owner, err := dialAs(t, d, "", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := testRepo(t)
	outside := filepath.Join(t.TempDir(), "outside")
	writeTestFile(t, filepath.Join(outside, "nested", "secret.txt"), secretText)
	writeTestFile(t, filepath.Join(outside, "secret.txt"), secretText)
	gitIn(t, outside, "init", "-q", "-b", "main")
	symlink(t, filepath.Join(outside, "nested"), filepath.Join(repo, "linked-dir"))
	symlink(t, filepath.Join(outside, "secret.txt"), filepath.Join(repo, "linked.txt"))
	symlink(t, filepath.Join(outside, "later.txt"), filepath.Join(repo, "dangling.txt"))
	if _, err := owner.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	return ctx, readTest{d: d, owner: owner, viewer: viewer, repo: repo, outside: outside}
}

func refused(err error) bool {
	return err != nil && strings.Contains(err.Error(), errReadOutside.Error())
}

// TestReadOnlyRequestsCheckTheirPaths walks the permission table, so a request that read-only sessions gain later fails here until readPathScopes says which paths it names.
func TestReadOnlyRequestsCheckTheirPaths(t *testing.T) {
	ctx, rt := newReadTest(t)
	sep := string(filepath.Separator)
	outsideDirs := map[string]string{
		"empty":            "",
		"file system root": filepath.VolumeName(rt.outside) + sep,
		"outside":          rt.outside,
		"relative":         ".",
		"parent":           rt.repo + sep + "..",
		"link":             filepath.Join(rt.repo, "linked-dir"),
		"parent of link":   filepath.Join(rt.repo, "linked-dir") + sep + "..",
		"beside a root":    rt.repo + "-other",
		"outer space":      rt.repo + " ",
	}
	for msgType := range inboundPermissions {
		scope, classified := readPathScopes[msgType]
		if !readOnlyPermissions.allowsInbound(msgType) {
			if classified {
				t.Errorf("%s needs more than read permissions; remove it from readPathScopes", msgType)
			}
			continue
		}
		if !classified {
			t.Errorf("a read-only session may send %s; say in readPathScopes which paths it names", msgType)
			continue
		}
		expectRefused := func(name string, payload map[string]any) {
			t.Helper()
			if err := rt.viewer.Call(ctx, msgType, payload, nil); !refused(err) {
				t.Errorf("%s with %s: want it refused, got %v", msgType, name, err)
			}
		}
		if msgType == protocol.MsgClientHeartbeat || msgType == protocol.MsgHubRouteFrame {
			// Applied on the read loop and never answered; they read nothing here.
			continue
		}
		switch scope {
		case readNoPath:
			// encoding/json takes the long s for an s.
			for key, value := range map[string]any{"cwd": rt.outside, "CWD": rt.outside, "path": rt.outside, "dir": rt.outside, "sourceDir": rt.outside, "ſourceDir": rt.outside, "repoRoot": rt.outside, "paths": []string{rt.outside}} {
				expectRefused(key, map[string]any{key: value})
			}
		case readCwd, readCwdOrNone:
			for name, dir := range outsideDirs {
				if dir != "" || scope == readCwd {
					expectRefused(name+" cwd", map[string]any{"cwd": dir})
				}
			}
		case readCwdFile:
			for name, dir := range outsideDirs {
				expectRefused(name+" cwd", map[string]any{"cwd": dir, "path": "secret.txt"})
			}
			for _, rel := range []string{"linked.txt", "linked-dir", "linked-dir/secret.txt", "dangling.txt", "../outside.txt"} {
				expectRefused("path "+rel, map[string]any{"cwd": rt.repo, "path": rel})
			}
		case readDir, readDirFiles:
			for name, dir := range outsideDirs {
				expectRefused(name+" dir", map[string]any{"dir": dir, "paths": []string{"secret.txt"}})
			}
			if scope == readDirFiles {
				expectRefused("a linked file", map[string]any{"dir": rt.repo, "paths": []string{"main.txt", "linked.txt"}})
			}
		case readKilnModel:
			for name, dir := range outsideDirs {
				expectRefused(name+" path", map[string]any{"path": dir})
			}
			expectRefused("a linked file", map[string]any{"path": filepath.Join(rt.repo, "linked.txt")})
		case readRecordedPath:
			if err := rt.viewer.Call(ctx, msgType, map[string]any{"path": "main.txt"}, nil); err != nil {
				t.Errorf("%s: %v", msgType, err)
			}
		default:
			t.Errorf("%s: scope %d is not tested", msgType, scope)
		}
	}
}

// TestAFolderBehindALinkIsListedForWhoMayReadIt lists links as folders to those who can open them, and tells a viewer neither what lies outside nor whether it is there.
func TestAFolderBehindALinkIsListedForWhoMayReadIt(t *testing.T) {
	ctx, rt := newReadTest(t)
	writeTestFile(t, filepath.Join(rt.repo, "docs", "a.txt"), "a")
	symlink(t, "docs", filepath.Join(rt.repo, "guide"))
	entry := func(list []protocol.FileEntry, err error, name string) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list, func(e protocol.FileEntry) bool { return e.Name == name })
		if i < 0 {
			t.Fatalf("no %s in %+v", name, list)
		}
		if list[i].IsDir {
			return list[i].Link + " folder"
		}
		return list[i].Link
	}
	for _, c := range []struct {
		name          string
		owner, viewer string
	}{
		{"guide", "followed folder", "followed folder"},
		{"linked-dir", "followed folder", "refused"},
		{"linked.txt", "followed", "refused"},
		{"dangling.txt", "missing", "refused"},
		{"main.txt", "", ""},
	} {
		for who, cl := range map[string]*client.Client{"owner": rt.owner, "viewer": rt.viewer} {
			want := c.owner
			if who == "viewer" {
				want = c.viewer
			}
			list, err := cl.ListFiles(ctx, rt.repo, "")
			if got := entry(list, err, c.name); got != want {
				t.Errorf("%s lists %s as %q, want %q", who, c.name, got, want)
			}
			found, err := cl.SearchFiles(ctx, rt.repo, c.name, 50)
			if got := entry(found, err, c.name); got != want {
				t.Errorf("%s finds %s as %q, want %q", who, c.name, got, want)
			}
		}
	}
	for who, cl := range map[string]*client.Client{"owner": rt.owner, "viewer": rt.viewer} {
		if list, err := cl.ListFiles(ctx, rt.repo, "guide"); err != nil || len(list) != 1 || list[0].Path != "guide/a.txt" {
			t.Errorf("%s opens the folder behind the link: %+v, %v", who, list, err)
		}
	}
	if list, err := rt.viewer.ListFiles(ctx, rt.repo, "linked-dir"); !refused(err) {
		t.Errorf("a viewer opens the folder outside: %+v, %v", list, err)
	}
}

// insideBlob is git's blob id of "inside\n".
const insideBlob = "5be24b7e8f4ff445fb089b101bb4f0f4909d84d5"

func TestViewerReadsRegisteredCheckouts(t *testing.T) {
	ctx, rt := newReadTest(t)
	for name, cl := range map[string]*client.Client{"viewer": rt.viewer, "owner": rt.owner} {
		if res, err := cl.ReadFile(ctx, rt.repo, "main.txt"); err != nil || res.Content != "inside\n" {
			t.Fatalf("%s read of the project = %+v, %v", name, res, err)
		}
		if b, err := cl.DownloadFile(ctx, rt.repo, "main.txt"); err != nil || string(b) != "inside\n" {
			t.Fatalf("%s download from the project = %q, %v", name, b, err)
		}
		if b, err := cl.DownloadFileVersion(ctx, rt.repo, "main.txt", insideBlob); err != nil || string(b) != "inside\n" {
			t.Fatalf("%s download of a version from the project = %q, %v", name, b, err)
		}
		if list, err := cl.ListFiles(ctx, rt.repo, ""); err != nil || len(list) == 0 {
			t.Fatalf("%s listing of the project = %v, %v", name, list, err)
		}
		if v, err := cl.FileVersion(ctx, rt.repo, "not-there.txt"); err != nil || v.Status != protocol.FileVersionMissing {
			t.Fatalf("%s version of a missing file = %+v, %v", name, v, err)
		}
	}

	// The binary download path has its own check.
	for _, c := range []struct{ cwd, path string }{{rt.outside, "secret.txt"}, {rt.repo, "linked.txt"}, {rt.repo, "linked-dir/secret.txt"}, {filepath.Join(rt.repo, "linked-dir"), "secret.txt"}, {rt.repo, filepath.Join(rt.repo, "linked.txt")}, {rt.repo, rt.repo + "/linked-dir/../linked.txt"}} {
		if b, err := rt.viewer.DownloadFile(ctx, c.cwd, c.path); !refused(err) {
			t.Fatalf("viewer download of %s in %s = %q, %v", c.path, c.cwd, b, err)
		}
		if b, err := rt.viewer.DownloadFileVersion(ctx, c.cwd, c.path, insideBlob); !refused(err) {
			t.Fatalf("viewer download of a version of %s in %s = %q, %v", c.path, c.cwd, b, err)
		}
		if b, err := rt.owner.DownloadFile(ctx, c.cwd, c.path); err != nil || string(b) != secretText {
			t.Fatalf("owner download of %s in %s = %q, %v", c.path, c.cwd, b, err)
		}
	}
	if res, err := rt.owner.ReadFile(ctx, rt.outside, "secret.txt"); err != nil || res.Content != secretText {
		t.Fatalf("owner read outside the project = %+v, %v", res, err)
	}

	// The diff shows a link as Git stores it, not the file behind it.
	diff, err := rt.viewer.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: rt.repo, Mode: protocol.DiffModeWorkingTree})
	if err != nil || len(diff.Files) == 0 {
		t.Fatalf("viewer diff = %+v, %v", diff, err)
	}
	if raw, _ := json.Marshal(diff); strings.Contains(string(raw), secretText) {
		t.Fatalf("the diff carries the content behind a link: %s", raw)
	}

	// A project icon is found by project ID, and may be a link too.
	projects, err := rt.d.store.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects = %+v, %v", projects, err)
	}
	writeTestFile(t, filepath.Join(rt.repo, "icon.svg"), "<svg/>")
	if icon, err := rt.viewer.ProjectIcon(ctx, projects[0].ID); err != nil || string(icon.Data) != "<svg/>" {
		t.Fatalf("viewer icon = %+v, %v", icon, err)
	}
	writeTestFile(t, filepath.Join(rt.repo, ".idea", "workspace.xml"), "<project/>")
	symlink(t, filepath.Join(rt.outside, "secret.txt"), filepath.Join(rt.repo, ".idea", "icon.svg"))
	if icon, err := rt.viewer.ProjectIcon(ctx, projects[0].ID); !refused(err) {
		t.Fatalf("viewer icon behind a link = %+v, %v", icon, err)
	}
	if icon, err := rt.owner.ProjectIcon(ctx, projects[0].ID); err != nil || string(icon.Data) != secretText {
		t.Fatalf("owner icon behind a link = %+v, %v", icon, err)
	}

	models := t.TempDir()
	writeTestFile(t, filepath.Join(models, "job", "model.glb"), "model")
	rt.d.kiln.outputRoot = func() (string, error) { return models, nil }
	if b, err := rt.viewer.KilnReadModel(ctx, filepath.Join(models, "job", "model.glb")); err != nil || string(b) != "model" {
		t.Fatalf("viewer read of a built model = %q, %v", b, err)
	}
}

// TestViewerReadsWhileALinkChanges changes a file for a link to the outside and back while a viewer reads it, so some links come between the check and the read. A refusal is fine, the text behind the link is not.
func TestViewerReadsWhileALinkChanges(t *testing.T) {
	ctx, rt := newReadTest(t)
	projects, err := rt.d.store.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects = %+v, %v", projects, err)
	}
	// Both have the same length, so only the version by its hash tells them apart. A link that stays inside works like the file.
	const inside = "inside, inside"
	outside := filepath.Join(rt.outside, "swapped.txt")
	writeTestFile(t, outside, secretText)
	leaked, err := rt.owner.FileVersion(ctx, rt.outside, "swapped.txt")
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(rt.repo, "real.txt")
	writeTestFile(t, real, inside)
	// The icon of a project of an IDE may be a link.
	writeTestFile(t, filepath.Join(rt.repo, ".idea", "workspace.xml"), "<project/>")
	const changing = ".idea/icon.svg"
	name := filepath.Join(rt.repo, changing)
	place := func(target string) {
		tmp := name + ".tmp"
		if err := os.Symlink(target, tmp); err != nil {
			t.Error(err)
		}
		if err := os.Rename(tmp, name); err != nil {
			t.Error(err)
		}
	}
	place(real)
	reads := map[string]func() (string, error){
		"read": func() (string, error) {
			res, err := rt.viewer.ReadFile(ctx, rt.repo, changing)
			return res.Content, err
		},
		"version": func() (string, error) {
			v, err := rt.viewer.FileVersion(ctx, rt.repo, changing)
			if err == nil && v.Error != "" {
				err = errors.New(v.Error)
			}
			if v.Revision == leaked.Revision {
				return secretText, err
			}
			return inside, err
		},
		"download": func() (string, error) {
			b, err := rt.viewer.DownloadFile(ctx, rt.repo, changing)
			return string(b), err
		},
		"sync": func() (string, error) {
			resp, err := rt.viewer.DirSyncRead(ctx, protocol.DirSyncReadRequest{Dir: rt.repo, Paths: []string{changing}})
			if err != nil || len(resp.Files) != 1 {
				return "", errors.Join(errors.New("no file"), err)
			}
			b, err := base64.StdEncoding.DecodeString(resp.Files[0].ContentBase64)
			return string(b), err
		},
		"model": func() (string, error) {
			b, err := rt.viewer.KilnReadModel(ctx, name)
			return string(b), err
		},
		"icon": func() (string, error) {
			icon, err := rt.viewer.ProjectIcon(ctx, projects[0].ID)
			if icon.Path == "" && err == nil {
				err = errors.New("no icon")
			}
			return string(icon.Data), err
		},
	}
	for what, read := range reads {
		if got, err := read(); err != nil || got != inside {
			t.Fatalf("%s through a link that stays inside = %q, %v", what, got, err)
		}
	}
	stop := make(chan struct{})
	var swapping sync.WaitGroup
	swapping.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				place(outside)
				place(real)
			}
		}
	})
	defer swapping.Wait()
	defer close(stop)
	for what, read := range reads {
		good, refusals := 0, 0
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			switch got, err := read(); {
			case strings.Contains(got, secretText):
				t.Errorf("%s gave the text behind a link to the outside, after %d good reads and %d refusals", what, good, refusals)
				end = time.Time{}
			case err != nil:
				refusals++
			case got == inside:
				good++
			}
		}
		if good == 0 || refusals == 0 {
			t.Logf("%s: %d good reads and %d refusals", what, good, refusals)
		}
	}
}

// TestViewerListsWhileALinkChanges is TestViewerReadsWhileALinkChanges for what goes through folders: a file and a folder give way to links to the outside and come back.
func TestViewerListsWhileALinkChanges(t *testing.T) {
	ctx, rt := newReadTest(t)
	const inside = "inside-text"
	file, folder := filepath.Join(rt.repo, "data.txt"), filepath.Join(rt.repo, "sub")
	kept := folder + ".kept"
	writeTestFile(t, file, inside)
	writeTestFile(t, filepath.Join(folder, "own.txt"), inside)
	secret := fmt.Sprintf("%x", sha256.Sum256([]byte(secretText)))
	manifest := func(dir string) (bool, error) {
		man, err := rt.viewer.DirSyncManifest(ctx, protocol.DirSyncManifestRequest{Dir: dir})
		return slices.ContainsFunc(man.Files, func(f protocol.DirSyncFileMeta) bool {
			return f.SHA256 == secret || strings.HasSuffix(f.RelPath, "secret.txt")
		}), errors.Join(err, readErr(man.ReadError))
	}
	// Each tells whether it saw something of the outside.
	lists := map[string]func() (bool, error){
		"list": func() (bool, error) {
			list, err := rt.viewer.ListFiles(ctx, rt.repo, "sub")
			return slices.ContainsFunc(list, func(e protocol.FileEntry) bool { return e.Name == "secret.txt" }), err
		},
		"manifest":             func() (bool, error) { return manifest(rt.repo) },
		"manifest of a folder": func() (bool, error) { return manifest(folder) },
		"text search": func() (bool, error) {
			res, err := rt.viewer.SearchFileContents(ctx, protocol.FileContentSearchRequest{Cwd: rt.repo, Query: "side"})
			return slices.ContainsFunc(res.Matches, func(m protocol.FileContentMatch) bool { return strings.Contains(m.Text, secretText) }), err
		},
	}
	for what, list := range lists {
		if leaked, err := list(); err != nil || leaked {
			t.Fatalf("%s with nothing changing: %t, %v", what, leaked, err)
		}
	}
	stop := make(chan struct{})
	var swapping sync.WaitGroup
	swapping.Go(func() {
		tmp := file + ".tmp"
		for {
			select {
			case <-stop:
				return
			default:
			}
			err := errors.Join(
				os.Symlink(filepath.Join(rt.outside, "secret.txt"), tmp), os.Rename(tmp, file),
				os.Rename(folder, kept), os.Symlink(rt.outside, folder),
				os.WriteFile(tmp, []byte(inside), 0o644), os.Rename(tmp, file),
				os.Remove(folder), os.Rename(kept, folder),
			)
			if err != nil {
				t.Error(err)
				return
			}
			// The walk of a search is only used again while no folder changes.
			time.Sleep(time.Millisecond)
		}
	})
	defer swapping.Wait()
	defer close(stop)
	for what, list := range lists {
		good, refusals := 0, 0
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			switch leaked, err := list(); {
			case leaked:
				t.Errorf("%s gave something of the outside, after %d good answers and %d refusals", what, good, refusals)
				end = time.Time{}
			case err != nil:
				refusals++
			default:
				good++
			}
		}
		t.Logf("%s: %d good answers and %d refusals", what, good, refusals)
	}
}

func readErr(text string) error {
	if text == "" {
		return nil
	}
	return errors.New(text)
}

// TestViewerWatchesOnlyWhatItMayRead replaces a watched file by a link to the outside.
func TestViewerWatchesOnlyWhatItMayRead(t *testing.T) {
	ctx, rt := newReadTest(t)
	inv, err := rt.d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}
	updates := make(chan protocol.FileVersion, 16)
	viewer, err := dialAs(t, rt.d, inv.Offer.AuthToken, client.EventHandlers{OnFileUpdate: func(ev protocol.FileUpdatePayload) { updates <- ev.Version }})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(rt.repo, "watched.txt")
	writeTestFile(t, file, "one")
	sub, err := viewer.SubscribeFile(ctx, rt.repo, "watched.txt")
	if err != nil || sub.Initial.Size != 3 {
		t.Fatalf("subscribe: %+v, %v", sub, err)
	}
	next := func(want func(protocol.FileVersion) bool, what string) {
		t.Helper()
		for {
			select {
			case v := <-updates:
				if v.Size == int64(len(secretText)) {
					t.Fatalf("an update tells about the file outside: %+v", v)
				}
				if want(v) {
					return
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("no update after %s", what)
			}
		}
	}
	writeTestFile(t, file, "two and more")
	next(func(v protocol.FileVersion) bool { return v.Size == 12 }, "a change")
	symlink(t, filepath.Join(rt.outside, "secret.txt"), file+".tmp")
	if err := os.Rename(file+".tmp", file); err != nil {
		t.Fatal(err)
	}
	next(func(v protocol.FileVersion) bool {
		return v.Status == protocol.FileVersionError && strings.Contains(v.Error, errReadOutside.Error())
	}, "a link to the outside")
}

// TestViewerReadsWorktreesOfRegisteredRepos covers both directions: a worktree of a registered project that is no workspace itself, and the directory a registered worktree shares from its unregistered main checkout.
func TestViewerReadsWorktreesOfRegisteredRepos(t *testing.T) {
	ctx, rt := newReadTest(t)
	for name, register := range map[string]func(repo, worktree string) string{
		"project":  func(repo, _ string) string { return repo },
		"worktree": func(_, worktree string) string { return worktree },
	} {
		t.Run(name, func(t *testing.T) {
			repo, worktree := testRepo(t)
			if _, err := rt.viewer.ReadFile(ctx, worktree, "main.txt"); !refused(err) {
				t.Fatalf("worktree of an unregistered repository: %v", err)
			}
			if _, err := rt.d.store.SaveWorkspace(protocol.Workspace{ID: "ws-" + name, Cwd: register(repo, worktree)}); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"main.txt", "node_modules/pkg/index.js"} {
				if _, err := rt.viewer.ReadFile(ctx, worktree, path); err != nil {
					t.Fatalf("read of %s in the worktree: %v", path, err)
				}
			}
			if st, err := rt.viewer.CheckoutStatus(ctx, worktree, ""); err != nil || st.Branch != "side" {
				t.Fatalf("worktree status = %+v, %v", st, err)
			}
		})
	}
}

func TestArchivedWorkspaceIsNotReadable(t *testing.T) {
	ctx, rt := newReadTest(t)
	ws := protocol.Workspace{ID: "ws-old", Cwd: rt.outside}
	for _, archived := range []bool{false, true} {
		ws.Archived = archived
		if _, err := rt.d.store.SaveWorkspace(ws); err != nil {
			t.Fatal(err)
		}
		_, err := rt.viewer.ReadFile(ctx, rt.outside, "secret.txt")
		if refused(err) != archived || (!archived && err != nil) {
			t.Fatalf("archived %v: %v", archived, err)
		}
	}
}

func TestReadOnlyMCPClientStaysInRegisteredWorkspaces(t *testing.T) {
	ctx, rt := newReadTest(t)
	status := func(preset protocol.MCPClientPreset, cwd string) string {
		t.Helper()
		res, err := rt.d.CreateMCPClient(protocol.CreateMCPClientRequest{Name: string(preset), Preset: preset})
		if err != nil {
			t.Fatal(err)
		}
		cs, err := connectSessionMCP(ctx, res.URL, res.Token)
		if err != nil {
			t.Fatal(err)
		}
		defer cs.Close()
		out, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "git_status", Arguments: map[string]any{"cwd": cwd}})
		if err != nil {
			t.Fatal(err)
		}
		return out.Content[0].(*sdkmcp.TextContent).Text
	}
	if got := status(protocol.MCPClientRead, rt.outside); !strings.Contains(got, errReadOutside.Error()) {
		t.Fatalf("read-only client outside the project: %s", got)
	}
	if got := status(protocol.MCPClientRead, rt.repo); strings.Contains(got, "permission denied") {
		t.Fatalf("read-only client in the project: %s", got)
	}
	if got := status(protocol.MCPClientSupervised, rt.outside); strings.Contains(got, "permission denied") {
		t.Fatalf("client that can write: %s", got)
	}
}

// TestReadPathsWithBrokenText names a link by bytes that are no UTF-8. The handler, which decodes the request with encoding/json, reads the replacement character in their place, and so must the check.
func TestReadPathsWithBrokenText(t *testing.T) {
	ctx, rt := newReadTest(t)
	symlink(t, filepath.Join(rt.outside, "nested"), filepath.Join(rt.repo, "\ufffd"))
	viewer := &wsClient{}
	viewer.setAuthLocked(true, readOnlyPermissions)
	cwd, err := json.Marshal(rt.repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"\ufffd", "\xff"} {
		data := []byte(`{"cwd":` + string(cwd) + `,"path":"` + name + `/secret.txt"}`)
		if err := rt.d.checkReadPaths(ctx, viewer, protocol.SessionMessage{Type: protocol.MsgFileReadReq, Data: data}); !errors.Is(err, errReadOutside) {
			t.Errorf("path %q through a link to the outside: %v", name, err)
		}
	}
}

// TestReadPathsAndHandlersReadTheSame sends requests with a value of the wrong type, which the path check does not know and the handler passes over. Both must find the same folder in them, however often and wherever it is named.
func TestReadPathsAndHandlersReadTheSame(t *testing.T) {
	ctx, rt := newReadTest(t)
	inside, _ := json.Marshal(rt.repo)
	outside, _ := json.Marshal(rt.outside)
	for _, c := range []struct{ name, data string }{
		{"the folder outside first", `{"mode":"working_tree","cwd":` + string(outside) + `,"ignoreWhitespace":"yes","cwd":` + string(inside) + `}`},
		{"the folder last", `{"mode":"working_tree","ignoreWhitespace":"yes","cwd":` + string(inside) + `}`},
	} {
		var diff protocol.CheckoutDiffResponse
		if err := rt.viewer.Call(ctx, protocol.MsgCheckoutDiffReq, json.RawMessage(c.data), &diff); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		raw, _ := json.Marshal(diff)
		if strings.Contains(string(raw), secretText) || !strings.Contains(string(raw), "linked.txt") {
			t.Errorf("%s: the diff is not the one of the project: %s", c.name, raw)
		}
	}
}
