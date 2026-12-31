//go:build !js

package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/internal/move"
	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Service provides safe workspace-scoped file listing, reading, writing, and directory search.
type Service struct {
	observerOnce sync.Once
	observer     *Observer

	gitMu   sync.RWMutex
	gitRuns map[string]*gitStatusRun // absolute workspace root -> its latest status read

	walkCache workspaceWalkCache
	trashed   trashedEntries

	extras atomic.Pointer[func(root string) []string] // see SetExtraDirs
}

func NewService() *Service { return &Service{} }

// Observer returns the service's shared file observer, creating it on first use.
func (s *Service) Observer() *Observer {
	s.observerOnce.Do(func() { s.observer = NewObserver(s) })
	return s.observer
}

// Close releases the file observer. Requests that still run get an observer that is closed.
func (s *Service) Close() {
	s.observerOnce.Do(func() { s.observer = &Observer{svc: s, closed: true} })
	s.observer.Close()
}

// resolveSafe is locate for an entry that is to be used, which a file of Kaji's own database must not be.
func resolveSafe(root, rel string) (string, error) {
	_, full, err := resolveSafeWithRoot(root, rel)
	return full, err
}

func resolveSafeWithRoot(root, rel string) (string, string, error) {
	absRoot, full, err := locateWithRoot(root, rel)
	if err == nil && store.OwnFile(full) {
		return "", "", store.ErrOwnFile
	}
	return absRoot, full, err
}

// locate finds the entry rel names in root. An absolute path names itself, so it must lie in root.
func locate(root, rel string) (string, error) {
	_, full, err := locateWithRoot(root, rel)
	return full, err
}

func locateWithRoot(root, rel string) (string, string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	cleanRel := filepath.Clean(rel)
	if filepath.IsAbs(cleanRel) {
		inside, ok := relativeInside(absRoot, cleanRel)
		if real, err := filepath.EvalSymlinks(absRoot); !ok && err == nil {
			inside, ok = relativeInside(real, cleanRel)
		}
		if !ok {
			return "", "", fmt.Errorf("%s is outside the workspace; give a path inside it, relative to its root", rel)
		}
		cleanRel = inside
	}
	if cleanRel == "." || cleanRel == "" {
		return absRoot, absRoot, nil
	}
	full := filepath.Join(absRoot, cleanRel)
	if full != absRoot && !strings.HasPrefix(full, absRoot+string(filepath.Separator)) {
		return "", "", errors.New("path escapes workspace root")
	}
	return absRoot, full, nil
}

// InWorkspace is how the workspace at root names the entry name: relative to root, in slashes. An absolute name must lie in root.
func InWorkspace(root, name string) (string, error) {
	full, err := locate(root, name)
	if err != nil {
		return "", err
	}
	return relativeTo(root, full), nil
}

func relativeInside(dir, path string) (string, bool) {
	if len(dir) > 0 && len(path) > len(dir) && strings.HasPrefix(path, dir) {
		var rel string
		if dir[len(dir)-1] == filepath.Separator {
			rel = path[len(dir):]
		} else if path[len(dir)] == filepath.Separator {
			rel = path[len(dir)+1:]
		}
		if rel != "" && !strings.Contains(rel, "..") && !strings.Contains(rel, "//") && filepath.IsLocal(rel) {
			return rel, true
		}
	}
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

// hiddenEntries are the VCS, dependency and build folders the file tree leaves out.
var hiddenEntries = map[string]bool{".git": true, "node_modules": true, ".nsgo": true}

// List returns directory entries inside root/rel sorted directories-first, a link to a folder among them, skipping heavy VCS/build dirs. A folder whose only entry is another folder comes as one entry with it, named "a/b" with the path of the innermost folder. The further folders of the workspace come last in the listing of its root.
func (s *Service) List(root, rel string) ([]protocol.FileEntry, error) {
	return s.Through(realpath.Plain).List(root, rel)
}

// List is Service.List for what the Reader may read.
func (r Reader) List(root, rel string) ([]protocol.FileEntry, error) {
	s := r.svc
	absRoot, dir, err := s.resolve(root, rel)
	if err != nil {
		return nil, err
	}
	found, err := r.place(dir)
	if err != nil {
		return nil, err
	}
	defer found.Close()
	folder, err := found.Folder()
	if err != nil {
		return nil, err
	}
	if folder != nil {
		defer folder.Close()
	}
	var dirRel string
	if dir != absRoot {
		dirRel = relativeToAbs(absRoot, dir)
		if dirRel == "." {
			dirRel = ""
		}
	}
	states := s.gitStates(absRoot)
	out, err := listDirEntries(folder, dir, dirRel, states)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Link != "" {
			r.follow(&out[i], filepath.Join(dir, out[i].Name))
		}
	}
	slices.SortFunc(out, func(a, b protocol.FileEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return compareLowerASCII(a.Name, b.Name)
	})
	if own, _ := filepath.Abs(root); absRoot != own {
		for i := range out {
			out[i].Path = filepath.ToSlash(filepath.Join(absRoot, filepath.FromSlash(out[i].Path)))
		}
	} else if dir == absRoot {
		out = append(out, s.extraEntries(root, out)...)
	}
	return out, nil
}

func compareLowerASCII(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		ca, cb := a[i], b[i]
		if ca >= 0x80 || cb >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

// onlyFolderDir returns the name of the single visible subdirectory inside the open folder f, or ("", false).
func onlyFolderDir(f *os.File) (string, bool) {
	// Enough entries to meet a second one past every hidden one, however many the folder holds.
	entries, _ := f.ReadDir(len(hiddenEntries) + 2)
	var only os.DirEntry
	for _, inner := range entries {
		if hiddenEntries[inner.Name()] {
			continue
		}
		if only != nil || !inner.IsDir() {
			return "", false
		}
		only = inner
	}
	if only == nil {
		return "", false
	}
	return only.Name(), true
}

// Reader reads the files that a Place finds.
type Reader struct {
	svc   *Service
	place realpath.Place
}

// Through returns a Reader for whoever may only read what place finds.
func (s *Service) Through(place realpath.Place) Reader { return Reader{s, place} }

// follow says where the link at path leads that e shows. What the Reader may not read stays unknown, also whether it exists.
func (r Reader) follow(e *protocol.FileEntry, path string) {
	file, err := r.place(path)
	if err != nil {
		e.Link = protocol.FileLinkRefused
		return
	}
	defer file.Close()
	info, err := file.Stat()
	switch {
	case err == nil:
		e.Link, e.IsDir = protocol.FileLinkFollowed, info.IsDir()
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.ENOTDIR):
		e.Link = protocol.FileLinkMissing
	default:
		e.Link = protocol.FileLinkRefused
	}
}

func (s *Service) Read(root, rel string) (protocol.FileReadResponse, error) {
	return s.Through(realpath.Plain).Read(root, rel)
}

func (r Reader) file(root, rel string) (realpath.File, error) {
	_, full, err := r.svc.resolve(root, rel)
	if err != nil {
		return realpath.File{}, err
	}
	return r.place(full)
}

// Read reads a file within root and detects language + binary content.
func (r Reader) Read(root, rel string) (protocol.FileReadResponse, error) {
	file, err := r.file(root, rel)
	if err != nil {
		return protocol.FileReadResponse{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return protocol.FileReadResponse{}, err
	}
	if info.IsDir() {
		return protocol.FileReadResponse{}, errors.New("cannot read a directory")
	}
	// Opening a named pipe waits for somebody to write into it.
	if !info.Mode().IsRegular() {
		return protocol.FileReadResponse{}, errors.New("requested path is not a file")
	}
	if info.Size() > MaxEditableFileBytes {
		kind, mimeType := classifyFile(rel, readSample(file))
		return protocol.FileReadResponse{
			Path:       rel,
			Size:       info.Size(),
			Binary:     true,
			Revision:   fileRevision(info, nil),
			ModifiedAt: formatModTime(info.ModTime()),
			Kind:       kind,
			MimeType:   mimeType,
		}, nil
	}
	b, err := file.ReadFile()
	if err != nil {
		return protocol.FileReadResponse{}, err
	}
	if int64(len(b)) != info.Size() {
		if fresh, serr := file.Stat(); serr == nil {
			info = fresh
		}
	}
	isBinary := bytes.IndexByte(b[:min(512, len(b))], 0) >= 0 || !utf8.Valid(b)
	kind, mimeType := classifyFileKnownBinary(rel, isBinary)
	resp := protocol.FileReadResponse{
		Path:       rel,
		Language:   DetectLanguage(rel),
		Size:       info.Size(),
		Binary:     isBinary,
		Revision:   fileRevision(info, b),
		ModifiedAt: formatModTime(info.ModTime()),
		Kind:       kind,
		MimeType:   mimeType,
	}
	if !isBinary {
		resp.Content = string(b)
	}
	return resp, nil
}

// Write creates or updates a file within root.
func (s *Service) Write(root, rel, content string) error {
	return s.WriteBytes(root, rel, []byte(content))
}

// WriteBytes creates or updates raw file bytes within root.
func (s *Service) WriteBytes(root, rel string, data []byte) error {
	defer s.changed(root, rel)
	base, full, err := s.resolve(root, rel)
	if err != nil {
		return err
	}
	if filepath.Dir(full) == filepath.Join(base, filepath.FromSlash(protocol.AttachmentUploadDir)) {
		return writeUpload(base, filepath.Base(full), data)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	info, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return os.WriteFile(full, data, 0o644)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("requested path is not a file")
	}
	// Replacing a file takes no permission to write to it, which its owner may have withheld.
	f, err := os.OpenFile(full, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_ = f.Close()
	return replaceFile(full, data, info.Mode().Perm(), nil)
}

// writeUpload writes the attachment name into the upload directory of the workspace at root. Nobody chose that directory when they attached a file, so unlike a path that somebody names it must not lead out of the workspace by a link.
//
// The directory keeps itself out of git: attachments are no part of the project, so they must not be committed with its changes nor make its worktree count as changed. The rule lives in the directory itself, which leaves the project's own ignore files alone.
//
// Note: see .agents/notes/implemented/bug-fix/2026-12-28-links-out-of-bot-folders.md.
func writeUpload(root, name string, data []byte) error {
	uploads := filepath.FromSlash(protocol.AttachmentUploadDir)
	dir, err := realpath.MakeIn(root, uploads, 0o755)
	if err != nil {
		return err
	}
	defer dir.Close()
	rule, err := dir.OpenFile(".gitignore", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err == nil {
		_, err = rule.WriteString("*\n")
		err = errors.Join(err, rule.Close())
	}
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	folder, name, err := realpath.OpenIn(filepath.Join(root, uploads, name), root)
	if err != nil {
		return err
	}
	defer folder.Close()
	info, err := folder.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return folder.WriteFile(name, data, 0o644)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("requested path is not a file")
	}
	// Replacing a file takes no permission to write to it, which its owner may have withheld.
	f, err := folder.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_ = f.Close()
	return realpath.ReplaceFile(folder, name, data, info.Mode().Perm())
}

// ReadBytes reads raw file bytes within root (up to 16 MiB).
func (s *Service) ReadBytes(root, rel string) ([]byte, error) {
	return s.Through(realpath.Plain).ReadBytes(root, rel)
}

// ReadBytes is Service.ReadBytes for what the Reader may read.
func (r Reader) ReadBytes(root, rel string) ([]byte, error) {
	return r.readWhole(root, rel, protocol.MaxFileDownloadBytes)
}

// ReadPicture is ReadBytes for a picture that is made smaller before it is sent, so its file can be larger than a download.
func (r Reader) ReadPicture(root, rel string) ([]byte, error) {
	return r.readWhole(root, rel, protocol.MaxPictureFileBytes)
}

func (r Reader) readWhole(root, rel string, limit int64) ([]byte, error) {
	file, err := r.file(root, rel)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("cannot read a directory")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("requested path is not a file")
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("file exceeds %s transfer limit", protocol.FormatBytes(uint64(limit)))
	}
	return file.ReadFile()
}

// ReadRange reads up to length bytes of a file within root from offset on, at most one download's worth, and returns the size of the whole file with them.
func (s *Service) ReadRange(root, rel string, offset, length int64) (data []byte, size int64, err error) {
	return s.Through(realpath.Plain).ReadRange(root, rel, offset, length)
}

// ReadRange is Service.ReadRange for what the Reader may read.
func (r Reader) ReadRange(root, rel string, offset, length int64) (data []byte, size int64, err error) {
	if offset < 0 || length <= 0 || length > protocol.MaxFileDownloadBytes {
		return nil, 0, errors.New("the range of the file is invalid")
	}
	file, err := r.file(root, rel)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}
	// Opening a pipe would wait for its other end.
	if !info.Mode().IsRegular() {
		return nil, 0, errors.New("only a file can be read in parts")
	}
	f, err := file.Open()
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	if info, err = f.Stat(); err != nil {
		return nil, 0, err
	}
	data = make([]byte, min(length, max(info.Size()-offset, 0)))
	n, err := f.ReadAt(data, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	return data[:n], info.Size(), nil
}

// Delete removes a file, or a folder with everything in it, for good. The workspace root itself is refused, and an entry that is not there is an error rather than a success.
func (s *Service) Delete(root, rel string) error {
	defer s.changed(root, rel)
	full, err := s.deletable(root, rel)
	if err != nil {
		return err
	}
	return os.RemoveAll(full)
}

// deletable finds the entry rel of root that is to be removed.
func (s *Service) deletable(root, rel string) (string, error) {
	base, full, err := s.resolve(root, rel)
	if err != nil {
		return "", err
	}
	if full == base {
		return "", errors.New("cannot delete the workspace root")
	}
	_, err = os.Lstat(full)
	return full, err
}

// Rename moves oldRel to newRel. It never replaces an existing entry, not even another link to the same file; a change of case alone is allowed, though a case-insensitive disk already finds the new name.
func (s *Service) Rename(root, oldRel, newRel string) error {
	defer s.changed(root, oldRel, newRel)
	oldBase, oldFull, err := s.resolve(root, oldRel)
	if err != nil {
		return err
	}
	newBase, newFull, err := s.resolve(root, newRel)
	if err != nil {
		return err
	}
	if oldFull == oldBase || newFull == newBase {
		return errors.New("cannot rename the workspace root")
	}
	recased := false
	if oldFull != newFull {
		// Lstat, so that a link counts as taken even when it leads nowhere.
		target, err := os.Lstat(newFull)
		if err == nil {
			source, err := os.Lstat(oldFull)
			if err != nil {
				return err
			}
			if !os.SameFile(source, target) || !strings.EqualFold(oldFull, newFull) {
				return fmt.Errorf("%q already exists", filepath.Base(newFull))
			}
			recased = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if recased || oldFull == newFull {
		return os.Rename(oldFull, newFull)
	}
	err = move.NoReplace(oldFull, newFull)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%q already exists", filepath.Base(newFull))
	}
	return err
}

// maxIgnoredSuggestions is how many files that Git ignores are among the suggestions at most, so that what a build leaves beside its sources does not take the places of others.
const maxIgnoredSuggestions = 10

// suggestEntries finds up to limit entries of the workspace at root with q in their path, those whose name begins with q first, then those with q elsewhere in their name. Files that Git ignores one by one, such as .env, come after the others that match as well: Search leaves them out, but here somebody asks for a file by its name.
func (s *Service) suggestEntries(root, q string, limit int) []protocol.DirectorySuggestion {
	absRoot, err := resolveSafe(root, ".")
	if err != nil {
		return nil
	}
	var byRank, ignored [3][]protocol.DirectorySuggestion
	for i, dir := range append([]string{absRoot}, s.searchDirs(root)...) {
		walk, err := s.cachedWorkspaceEntries(context.Background(), dir)
		if err != nil {
			continue
		}
		rankSuggestions(&byRank, walk.entries, q, limit, i > 0)
		rankSuggestions(&ignored, walk.ignored, q, maxIgnoredSuggestions, i > 0)
	}
	named := slices.Concat(ignored[0], ignored[1])
	named = named[:min(maxIgnoredSuggestions, len(named))]
	below := ignored[2][:min(maxIgnoredSuggestions-len(named), len(ignored[2]))]
	out := slices.Concat(byRank[0], byRank[1], named, byRank[2], below)
	return out[:min(limit, len(out))]
}

// rankSuggestions adds the entries with q in their path to byRank, up to limit for each rank: those whose name begins with q, those with q elsewhere in their name, and the rest. Entries of a further folder have their full path.
func rankSuggestions(byRank *[3][]protocol.DirectorySuggestion, entries []cachedWalkEntry, q string, limit int, further bool) {
	for i := range entries {
		e := &entries[i]
		at := strings.LastIndex(e.lowerRel, q)
		if at < 0 {
			continue
		}
		rank := 2
		if name := e.lowerRel[e.baseStart:]; strings.HasPrefix(name, q) {
			rank = 0
		} else if at >= e.baseStart {
			rank = 1
		}
		if len(byRank[rank]) == limit {
			continue
		}
		p := e.rel
		if further {
			p = filepath.ToSlash(e.absPath)
		}
		byRank[rank] = append(byRank[rank], protocol.DirectorySuggestion{Path: p, Name: e.name, IsDir: e.isDir})
	}
}

// SuggestDirectories searches either cwd (relative workspace entries) or user home (absolute project paths).
func (s *Service) SuggestDirectories(cwd, query string, limit int) []protocol.DirectorySuggestion {
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 50)
	q := strings.ToLower(strings.TrimSpace(query))
	var out []protocol.DirectorySuggestion

	if cwd != "" {
		return s.suggestEntries(cwd, asciiLowerString(strings.TrimSpace(query)), limit)
	}

	// Host project directory discovery under home/Workspace or home.
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	searchRoot := home
	if strings.HasPrefix(query, "/") || strings.HasPrefix(query, "~") {
		expanded := query
		if strings.HasPrefix(expanded, "~") {
			expanded = filepath.Join(home, strings.TrimPrefix(expanded, "~"))
		}
		if info, err := os.Stat(expanded); err == nil && info.IsDir() {
			searchRoot = expanded
			q = ""
		} else {
			searchRoot = filepath.Dir(expanded)
			q = strings.ToLower(filepath.Base(expanded))
		}
	}
	entries, err := os.ReadDir(searchRoot)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Name()), q) {
			continue
		}
		full := filepath.Join(searchRoot, e.Name())
		_, gitErr := os.Stat(filepath.Join(full, ".git"))
		out = append(out, protocol.DirectorySuggestion{
			Path:  full,
			Name:  e.Name(),
			IsDir: true,
			IsGit: gitErr == nil,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// DetectLanguage maps file extensions to Chroma/editor language names.
func DetectLanguage(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".go":
		return "go"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx", ".mjs":
		return "javascript"
	case ".rs":
		return "rust"
	case ".py":
		return "python"
	case ".yaml", ".yml":
		return "yaml"
	case ".json":
		return "json"
	case ".md", ".markdown":
		return "markdown"
	case ".sh", ".zsh", ".bash":
		return "bash"
	case ".sql":
		return "sql"
	case ".css":
		return "css"
	case ".html", ".htm":
		return "html"
	case ".toml":
		return "toml"
	case ".swift":
		return "swift"
	case ".kt":
		return "kotlin"
	case ".java":
		return "java"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".hpp":
		return "cpp"
	default:
		return "plaintext"
	}
}
