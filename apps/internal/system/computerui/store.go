// Package computerui shows a phone the user interface of its computer: it keeps what the computer hands out (protocol.PhoneUI) on the device, and serves it to a web view of the app.
package computerui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrTooNew is a user interface that expects more of the app than this version has.
var ErrTooNew = errors.New("the interface of the computer needs a newer app")

// Store is a folder of files named by their hash, with a record for each computer that says which of them make up its user interface.
type Store struct {
	dir string
	mu  sync.Mutex
}

func NewStore(dir string) *Store { return &Store{dir: dir} }

func (s *Store) file(sum string) string { return filepath.Join(s.dir, "files", sum) }

// Name is what the computer is called wherever something is kept for it alone: its record here, and the web view's own store.
func Name(computer string) string {
	sum := sha256.Sum256([]byte(computer))
	return hex.EncodeToString(sum[:8])
}

func (s *Store) record(computer string) string {
	return filepath.Join(s.dir, Name(computer)+".json")
}

// check refuses what a computer must not send: names that lead elsewhere, hashes that are none, and more than fits.
func check(ui protocol.PhoneUI) error {
	if ui.Contract > protocol.PhoneUIContract {
		return ErrTooNew
	}
	left, index := int64(protocol.MaxPhoneUIBytes), false
	for _, f := range ui.Files {
		if sum, err := hex.DecodeString(f.SHA256); err != nil || len(sum) != sha256.Size {
			return fmt.Errorf("%q has no valid hash", f.Path)
		}
		if f.Path != path.Clean(f.Path) || !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return fmt.Errorf("unexpected path %q", f.Path)
		}
		if f.Size < 0 || f.Size > left {
			return errors.New("the interface is too large")
		}
		left -= f.Size
		index = index || f.Path == "index.html"
	}
	if ui.Revision == "" || !index {
		return errors.New("the interface has no page")
	}
	return nil
}

func (s *Store) whole(f protocol.PhoneUIFile) bool {
	info, err := os.Stat(s.file(f.SHA256))
	return err == nil && info.Size() == f.Size
}

// Load returns what was kept of the computer, if all of it is there.
func (s *Store) Load(computer string) (protocol.PhoneUI, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ui, err := s.load(s.record(computer))
	return ui, err == nil && check(ui) == nil && !slices.ContainsFunc(ui.Files, func(f protocol.PhoneUIFile) bool { return !s.whole(f) })
}

func (s *Store) load(record string) (ui protocol.PhoneUI, err error) {
	data, err := os.ReadFile(record)
	if err != nil {
		return ui, err
	}
	return ui, jsonv2.Unmarshal(data, &ui)
}

// Keep downloads the files of ui that are not here yet with read, and records ui for the computer once all of them have arrived whole.
func (s *Store) Keep(ctx context.Context, computer string, ui protocol.PhoneUI, read func(context.Context, protocol.PhoneUIFile, io.Writer) error) error {
	if err := check(ui); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Join(s.dir, "files"), 0o700); err != nil {
		return err
	}
	for _, f := range ui.Files {
		if s.whole(f) {
			continue
		}
		if err := s.fetch(ctx, f, read); err != nil {
			return fmt.Errorf("%s: %w", f.Path, err)
		}
	}
	data, err := jsonv2.Marshal(ui)
	if err != nil {
		return err
	}
	return s.write(s.record(computer), func(w io.Writer) error { _, err := w.Write(data); return err })
}

func (s *Store) fetch(ctx context.Context, f protocol.PhoneUIFile, read func(context.Context, protocol.PhoneUIFile, io.Writer) error) error {
	sum := sha256.New()
	return s.write(s.file(f.SHA256), func(w io.Writer) error {
		if err := read(ctx, f, io.MultiWriter(w, sum)); err != nil {
			return err
		}
		if hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
			return errors.New("the file arrived damaged")
		}
		return nil
	})
}

// write puts a file in its place once all of it is written.
func (s *Store) write(name string, fill func(io.Writer) error) error {
	to, err := os.CreateTemp(s.dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(to.Name())
	if err := errors.Join(fill(to), to.Close()); err != nil {
		return err
	}
	return os.Rename(to.Name(), name)
}

// Drop forgets the user interface of a computer.
func (s *Store) Drop(computer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = os.Remove(s.record(computer))
}

// Tidy removes the files that no computer's user interface has, nor shown, which a page may still load.
func (s *Store) Tidy(shown protocol.PhoneUI) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := map[string]bool{}
	add := func(ui protocol.PhoneUI) {
		for _, f := range ui.Files {
			keep[f.SHA256] = true
		}
	}
	add(shown)
	records, _ := filepath.Glob(filepath.Join(s.dir, "*.json"))
	for _, r := range records {
		if ui, err := s.load(r); err == nil {
			add(ui)
		}
	}
	files, _ := os.ReadDir(filepath.Join(s.dir, "files"))
	for _, f := range files {
		if !keep[f.Name()] {
			_ = os.Remove(s.file(f.Name()))
		}
	}
	pending, _ := filepath.Glob(filepath.Join(s.dir, ".pending-*"))
	for _, p := range pending {
		_ = os.Remove(p)
	}
}
