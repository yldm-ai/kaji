package store

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
)

// openStores has the path of the database of every store this process has open, by *Store.
var openStores sync.Map

type openStorePaths struct {
	st    *Store
	paths [3]string
}

type openStoreListSnapshot struct {
	gen     uint64
	entries []openStorePaths
}

var (
	openStoresMu   sync.Mutex
	openStoresList []openStorePaths
	openStoresSeq  uint64
	openStoreSnap  atomic.Pointer[openStoreListSnapshot]
)

func registerOpenStore(s *Store, dsn string) {
	openStores.Store(s, dsn)
	openStoresMu.Lock()
	openStoresList = append(openStoresList, openStorePaths{
		st:    s,
		paths: [3]string{dsn, dsn + "-wal", dsn + "-shm"},
	})
	openStoresSeq++
	cp := make([]openStorePaths, len(openStoresList))
	copy(cp, openStoresList)
	openStoreSnap.Store(&openStoreListSnapshot{gen: openStoresSeq, entries: cp})
	openStoresMu.Unlock()
}

func unregisterOpenStore(s *Store) {
	openStores.Delete(s)
	openStoresMu.Lock()
	for i := range openStoresList {
		if openStoresList[i].st == s {
			openStoresList = append(openStoresList[:i], openStoresList[i+1:]...)
			break
		}
	}
	openStoresSeq++
	if len(openStoresList) == 0 {
		openStoreSnap.Store(nil)
	} else {
		cp := make([]openStorePaths, len(openStoresList))
		copy(cp, openStoresList)
		openStoreSnap.Store(&openStoreListSnapshot{gen: openStoresSeq, entries: cp})
	}
	openStoresMu.Unlock()
}

// ErrOwnFile is the refusal to touch a file of Kaji's own database.
var ErrOwnFile = errors.New("the file belongs to Kaji itself, which is using it")

// OwnFile reports whether path is, or leads to, a file of a database this process has open. Closing any such file drops the locks SQLite has on it, so after a read of kaji.db the next other process to close it, such as the CLI, deletes the write-ahead log still in use, and with it what was saved.
func OwnFile(path string) bool {
	snap := openStoreSnap.Load()
	if snap == nil || len(snap.entries) == 0 {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	for _, entry := range snap.entries {
		for _, dbPath := range entry.paths {
			// Not a comparison of names, which can differ in case or by a link.
			if file, err := os.Stat(dbPath); err == nil && os.SameFile(info, file) {
				return true
			}
		}
	}
	return false
}

type ownFileSnapshot struct {
	gen          uint64
	infos        []os.FileInfo
	missingPaths []string
}

// OwnFileMatcher caches os.FileInfo for open SQLite database files across bulk directory scans
// (such as content search and directory sync manifest builds), avoiding repeated stat syscalls on
// the database, WAL, and SHM files for every scanned path while preserving exact os.SameFile semantics.
// Safe for concurrent use by multiple goroutines.
type OwnFileMatcher struct {
	snap atomic.Pointer[ownFileSnapshot]
}

// NewOwnFileMatcher captures a matcher for the currently open SQLite stores.
func NewOwnFileMatcher() *OwnFileMatcher {
	m := &OwnFileMatcher{}
	if snap := openStoreSnap.Load(); snap != nil && len(snap.entries) > 0 {
		m.refresh(snap)
	}
	return m
}

func (m *OwnFileMatcher) refresh(cur *openStoreListSnapshot) *ownFileSnapshot {
	s := &ownFileSnapshot{
		gen:   cur.gen,
		infos: make([]os.FileInfo, 0, len(cur.entries)*3),
	}
	for _, entry := range cur.entries {
		for _, dbPath := range entry.paths {
			if fi, err := os.Stat(dbPath); err == nil {
				s.infos = append(s.infos, fi)
			} else {
				s.missingPaths = append(s.missingPaths, dbPath)
			}
		}
	}
	m.snap.Store(s)
	return s
}

// Match reports whether path is, or leads to, a file of a database this process has open.
func (m *OwnFileMatcher) Match(path string) bool {
	cur := openStoreSnap.Load()
	if cur == nil || len(cur.entries) == 0 {
		return false
	}
	if m == nil {
		return OwnFile(path)
	}
	s := m.snap.Load()
	if s == nil || s.gen != cur.gen {
		s = m.refresh(cur)
	}
	if len(s.infos) == 0 && len(s.missingPaths) == 0 {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	for _, fi := range s.infos {
		if os.SameFile(info, fi) {
			return true
		}
	}
	for _, dbPath := range s.missingPaths {
		if fi, err := os.Stat(dbPath); err == nil && os.SameFile(info, fi) {
			return true
		}
	}
	return false
}

// ReadFile is os.ReadFile for a file the user names, or one below a folder the user names. It leaves the files of Kaji's own database alone.
func ReadFile(path string) ([]byte, error) {
	if OwnFile(path) {
		return nil, ErrOwnFile
	}
	return os.ReadFile(path)
}
