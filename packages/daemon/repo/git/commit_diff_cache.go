//go:build !js

package git

import (
	"container/list"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	maxCachedCommitDiffs     = 256
	maxCachedCommitDiffBytes = 4 << 20
)

type commitDiffKey struct {
	commonDir string
	sha       string
	path      string
	oldPath   string
}

type gitAttrStamp struct {
	rootAttrs fastFileMeta
	infoAttrs fastFileMeta
	// read is when, zero for a diff that no attributes are read for.
	read time.Time
}

func (a gitAttrStamp) same(b gitAttrStamp) bool {
	return a.rootAttrs == b.rootAttrs && a.infoAttrs == b.infoAttrs
}

// folderAttrs is the .gitattributes of a folder below the top of the repository, by its path from there.
type folderAttrs struct {
	dir  string
	meta fastFileMeta
}

// readFolderAttrs looks at the .gitattributes of every folder that files are in, where git reads them besides the one at the top.
func readFolderAttrs(layout repoLayout, files []protocol.CheckoutDiffFile) []folderAttrs {
	var out []folderAttrs
	seen := make(map[string]struct{})
	for i := range files {
		for dir := path.Dir(files[i].Path); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if _, ok := seen[dir]; ok {
				break
			}
			seen[dir] = struct{}{}
			out = append(out, folderAttrs{dir: strings.Clone(dir), meta: statFolderAttrs(layout, dir)})
		}
	}
	return out
}

func statFolderAttrs(layout repoLayout, dir string) fastFileMeta {
	return fastStat(filepath.Join(layout.topLevel, filepath.FromSlash(dir), ".gitattributes"))
}

func sameFolderAttrs(layout repoLayout, folders []folderAttrs) bool {
	for _, f := range folders {
		if statFolderAttrs(layout, f.dir) != f.meta {
			return false
		}
	}
	return true
}

// writtenSince reports whether one of folders was written after at or just before, when a diff begun at at may have read what was there earlier.
func writtenSince(folders []folderAttrs, at time.Time) bool {
	after := at.Add(-time.Second).UnixNano()
	return slices.ContainsFunc(folders, func(f folderAttrs) bool { return f.meta.exists && f.meta.modNano >= after })
}

func readGitAttrStampLayout(layout repoLayout) gitAttrStamp {
	rootP := layout.rootAttrsPath
	if rootP == "" {
		rootP = filepath.Join(layout.topLevel, ".gitattributes")
	}
	infoP := layout.infoAttrsPath
	if infoP == "" {
		infoP = filepath.Join(layout.commonDir, "info", "attributes")
	}
	return gitAttrStamp{
		rootAttrs: fastStat(rootP),
		infoAttrs: fastStat(infoP),
		read:      time.Now(),
	}
}

type cachedCommitDiff struct {
	key     commitDiffKey
	stamp   gitAttrStamp
	folders []folderAttrs
	resp    protocol.CommitDiffResponse
}

// commitDiffCache is a bounded LRU cache of immutable CommitDiff responses keyed by
// (commonDir, resolvedFullSHA, path, oldPath), validated against .gitattributes stamps.
type commitDiffCache struct {
	mu      sync.Mutex
	entries map[commitDiffKey]*list.Element
	lru     *list.List
}

func (c *commitDiffCache) get(key commitDiffKey, layout repoLayout, cwd string) (protocol.CommitDiffResponse, bool) {
	c.mu.Lock()
	if c.entries == nil {
		c.mu.Unlock()
		return protocol.CommitDiffResponse{}, false
	}
	elem := c.entries[key]
	if elem == nil {
		c.mu.Unlock()
		return protocol.CommitDiffResponse{}, false
	}
	entry := elem.Value.(*cachedCommitDiff)
	expectedStamp, folders := entry.stamp, entry.folders
	resp := entry.resp
	c.lru.MoveToFront(elem)
	c.mu.Unlock()

	if !readGitAttrStampLayout(layout).same(expectedStamp) || !sameFolderAttrs(layout, folders) {
		c.mu.Lock()
		if cur := c.entries[key]; cur == elem {
			c.lru.Remove(elem)
			delete(c.entries, key)
		}
		c.mu.Unlock()
		return protocol.CommitDiffResponse{}, false
	}

	return cloneCommitDiffResponse(resp, cwd), true
}

func (c *commitDiffCache) set(key commitDiffKey, layout repoLayout, stamp gitAttrStamp, resp protocol.CommitDiffResponse) {
	if commitDiffSizeBytes(&resp) > maxCachedCommitDiffBytes {
		return
	}
	folders := readFolderAttrs(layout, resp.Files)
	if writtenSince(folders, stamp.read) {
		return
	}
	stored := cloneCommitDiffResponse(resp, "")
	stored.Files = ownDiffFiles(resp.Files)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[commitDiffKey]*list.Element, 32)
		c.lru = list.New()
	}
	if elem, ok := c.entries[key]; ok {
		entry := elem.Value.(*cachedCommitDiff)
		entry.stamp, entry.folders = stamp, folders
		entry.resp = stored
		c.lru.MoveToFront(elem)
		return
	}
	elem := c.lru.PushFront(&cachedCommitDiff{
		key:     key,
		stamp:   stamp,
		folders: folders,
		resp:    stored,
	})
	c.entries[key] = elem
	for len(c.entries) > maxCachedCommitDiffs {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.lru.Remove(oldest)
		delete(c.entries, oldest.Value.(*cachedCommitDiff).key)
	}
}

const (
	maxCachedBranchDiffs     = 128
	maxCachedBranchDiffBytes = 4 << 20
)

type branchDiffKey struct {
	commonDir        string
	baseOID          string
	headOID          string
	pathsKey         string
	ignoreWhitespace bool
	loadGenerated    bool
	statOnly         bool
}

type cachedBranchDiff struct {
	key       branchDiffKey
	stamp     gitAttrStamp
	folders   []folderAttrs
	files     []protocol.CheckoutDiffFile
	truncated bool
}

// branchDiffCache is a bounded LRU cache of immutable DiffModeBranchBase comparisons
// keyed by (commonDir, baseOID, headOID, options), validated against .gitattributes stamps.
type branchDiffCache struct {
	mu      sync.Mutex
	entries map[branchDiffKey]*list.Element
	lru     *list.List
}

func (c *branchDiffCache) get(key branchDiffKey, layout repoLayout) ([]protocol.CheckoutDiffFile, bool, bool) {
	c.mu.Lock()
	if c.entries == nil {
		c.mu.Unlock()
		return nil, false, false
	}
	elem := c.entries[key]
	if elem == nil {
		c.mu.Unlock()
		return nil, false, false
	}
	entry := elem.Value.(*cachedBranchDiff)
	expectedStamp, folders := entry.stamp, entry.folders
	files := entry.files
	truncated := entry.truncated
	c.lru.MoveToFront(elem)
	c.mu.Unlock()

	if !key.statOnly && (!readGitAttrStampLayout(layout).same(expectedStamp) || !sameFolderAttrs(layout, folders)) {
		c.mu.Lock()
		if cur := c.entries[key]; cur == elem {
			c.lru.Remove(elem)
			delete(c.entries, key)
		}
		c.mu.Unlock()
		return nil, false, false
	}
	if files != nil {
		return slices.Clone(files), truncated, true
	}
	return nil, truncated, true
}

func (c *branchDiffCache) set(key branchDiffKey, layout repoLayout, stamp gitAttrStamp, files []protocol.CheckoutDiffFile, truncated bool) {
	if diffFilesSizeBytes(files) > maxCachedBranchDiffBytes {
		return
	}
	var folders []folderAttrs
	if !key.statOnly {
		if folders = readFolderAttrs(layout, files); writtenSince(folders, stamp.read) {
			return
		}
	}
	stored := ownDiffFiles(files)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[branchDiffKey]*list.Element, 16)
		c.lru = list.New()
	}
	if elem, ok := c.entries[key]; ok {
		entry := elem.Value.(*cachedBranchDiff)
		entry.stamp, entry.folders = stamp, folders
		entry.files = stored
		entry.truncated = truncated
		c.lru.MoveToFront(elem)
		return
	}
	elem := c.lru.PushFront(&cachedBranchDiff{
		key:       key,
		stamp:     stamp,
		folders:   folders,
		files:     stored,
		truncated: truncated,
	})
	c.entries[key] = elem
	for len(c.entries) > maxCachedBranchDiffs {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.lru.Remove(oldest)
		delete(c.entries, oldest.Value.(*cachedBranchDiff).key)
	}
}

// ownDiffFiles copies files for a cache. Their names and patches are parts of git's output, which has the changes a diff leaves out too, such as those of a large generated file, and a part keeps all of it in memory. The contents are read one by one and shared with the blob cache.
func ownDiffFiles(files []protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	out := slices.Clone(files)
	for i := range out {
		f := &out[i]
		f.Path, f.OldPath, f.Patch = strings.Clone(f.Path), strings.Clone(f.OldPath), strings.Clone(f.Patch)
		f.OldBlob, f.NewBlob = strings.Clone(f.OldBlob), strings.Clone(f.NewBlob)
	}
	return out
}

func diffFilesSizeBytes(files []protocol.CheckoutDiffFile) int {
	n := 0
	for i := range files {
		f := &files[i]
		n += len(f.Patch) + len(f.OldContent) + len(f.NewContent) + len(f.Path) + len(f.OldPath)
	}
	return n
}

func cloneCommitDiffResponse(resp protocol.CommitDiffResponse, cwd string) protocol.CommitDiffResponse {
	out := resp
	out.Cwd = cwd
	if resp.Files != nil {
		out.Files = slices.Clone(resp.Files)
	}
	return out
}

func commitDiffSizeBytes(resp *protocol.CommitDiffResponse) int {
	n := len(resp.Patch) + len(resp.Subject)
	for i := range resp.Files {
		f := &resp.Files[i]
		n += len(f.Patch) + len(f.OldContent) + len(f.NewContent) + len(f.Path) + len(f.OldPath)
	}
	return n
}
