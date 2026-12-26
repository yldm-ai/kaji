//go:build !js

// Package trash moves files and folders to the trash of the computer it runs on, and back. It never deletes: what cannot go to the trash stays where it is.
package trash

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/internal/move"
)

// ErrUnsupported means that Kaji knows no trash on this system.
var ErrUnsupported = errors.New("Kaji cannot use the trash of this system")

// Item is an entry that Move put in the trash.
type Item struct {
	// From is where the entry was, and Path where it is now.
	From, Path string
	// info is the file that describes the entry to the desktop, on systems that keep one.
	info string
	// entry is what was moved, to know it again.
	entry fs.FileInfo
}

// Move puts the file, folder or link at path in the trash. A link goes there itself, not what it leads to.
func Move(path string) (Item, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Item{}, err
	}
	if _, err := os.Lstat(abs); err != nil {
		return Item{}, err
	}
	item, err := toTrash(abs)
	if err == nil {
		// Read only now: some disks give an entry a new identity with its new name.
		item.entry, _ = os.Lstat(item.Path)
	}
	return item, err
}

// Restore puts the entry back where it was. It never takes the place of something that is there by now.
func (i Item) Restore() error {
	if _, err := os.Lstat(i.From); err == nil {
		return fmt.Errorf("%q already exists", filepath.Base(i.From))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	entry, err := os.Lstat(i.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// The trash may have been emptied, and have got another entry of that name.
	if err != nil || !os.SameFile(entry, i.entry) {
		return fmt.Errorf("%q is no longer in the trash", filepath.Base(i.From))
	}
	if err := os.MkdirAll(filepath.Dir(i.From), 0o755); err != nil {
		return err
	}
	if err := move.NoReplace(i.Path, i.From); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%q already exists", filepath.Base(i.From))
		}
		return err
	}
	if i.info != "" {
		_ = os.Remove(i.info)
	}
	return nil
}
