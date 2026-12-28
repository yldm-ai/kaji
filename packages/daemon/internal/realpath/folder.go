//go:build !js

package realpath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/google/uuid"
)

// LinkError is the refusal of a path with a link that leads out of the folders it must stay in, or in a circle.
type LinkError struct {
	// Link is the first such link on the way, and Folder the first of the folders.
	Link, Folder string
	Circle       bool
}

func (e *LinkError) Error() string {
	if e.Circle {
		return fmt.Sprintf("%q is a link that leads in a circle", e.Link)
	}
	return fmt.Sprintf("%q is a link that leads out of %q", e.Link, e.Folder)
}

// OpenIn opens the one of folders that holds path once the links on the way are followed, and gives the name of path in it. A link may lead from one of the folders into another; one that leads out of all of them is a LinkError. The folder is held open and names are opened from there, so a link that takes the place of a folder in the meantime leads nowhere. path need not exist, but one of folders must.
func OpenIn(path string, folders ...string) (*os.Root, string, error) {
	infos := make([]os.FileInfo, 0, len(folders))
	var missing error
	for _, folder := range folders {
		info, err := os.Stat(folder)
		if err == nil {
			infos = append(infos, info)
		} else if missing == nil {
			missing = err
		}
	}
	if len(infos) == 0 {
		return nil, "", missing
	}
	dir, name := folderOf(Follow(path), infos)
	if dir == "" {
		return nil, "", leadsOut(path, folders[0], infos)
	}
	root, err := os.OpenRoot(dir)
	return root, name, err
}

// MakeIn opens sub, a folder in dir, and makes it when it is missing. A link on the way may lead anywhere in dir, but not out of it.
func MakeIn(dir, sub string, perm os.FileMode) (*os.Root, error) {
	root, name, err := OpenIn(filepath.Join(dir, sub), dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.MkdirAll(name, perm); err != nil {
		return nil, err
	}
	return root.OpenRoot(name)
}

// ReadIn reads a file in dir. A link on the way may lead anywhere in dir, but not out of it.
func ReadIn(dir, name string) ([]byte, error) {
	root, name, err := OpenIn(filepath.Join(dir, name), dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(name)
}

// ReplaceFile writes the file name of root through a temporary file and a rename, so it always holds either its old content or all of the new. A link in its place is replaced, not followed.
func ReplaceFile(root *os.Root, name string, data []byte, perm os.FileMode) error {
	tmp := filepath.Join(filepath.Dir(name), ".tmp-"+uuid.NewString())
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}

// folderOf is the innermost of folders that holds the resolved path real, and the name of real in it. Folders are compared as the system knows them, since their names can differ in case or by a link. It is "" for a path that lies in none of them.
func folderOf(real string, folders []os.FileInfo) (dir, name string) {
	for dir, name = real, "."; dir != ""; {
		if info, err := os.Stat(dir); err == nil && slices.ContainsFunc(folders, func(folder os.FileInfo) bool { return os.SameFile(folder, info) }) {
			return dir, name
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir, name = parent, filepath.Join(filepath.Base(dir), name)
	}
	return "", ""
}

// leadsOut names the first link on the way to path that leaves the folders.
func leadsOut(path, folder string, folders []os.FileInfo) error {
	link := path
	for at := path; ; at = filepath.Dir(at) {
		if dir, _ := folderOf(Follow(at), folders); dir != "" || at == filepath.Dir(at) {
			break
		}
		link = at
	}
	return &LinkError{Link: link, Folder: folder, Circle: Follow(link) == ""}
}
