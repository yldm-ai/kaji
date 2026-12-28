//go:build !js

package realpath

import "os"

// File is a file that was found. Its folder can be held open: names are opened from there, so a link that takes the place of the file, or of a folder on the way, leads nowhere outside.
type File struct {
	root *os.Root
	name string
}

// Place finds the file of an absolute path for whoever asks for it, or refuses it. The caller closes the File.
type Place func(path string) (File, error)

// Plain finds every file by its path, as the os package does.
func Plain(path string) (File, error) { return File{name: path}, nil }

// Inside finds the file name of folder, which it holds open.
func Inside(folder, name string) (File, error) {
	root, err := os.OpenRoot(folder)
	return File{root: root, name: name}, err
}

// Folder holds open the folder that was found, so that everything in it is reached from there. It is nil for a File that is known by its path only.
func (f File) Folder() (*os.Root, error) {
	if f.root == nil {
		return nil, nil
	}
	return f.root.OpenRoot(f.name)
}

func (f File) Stat() (os.FileInfo, error) {
	if f.root == nil {
		return os.Stat(f.name)
	}
	return f.root.Stat(f.name)
}

func (f File) Open() (*os.File, error) {
	if f.root == nil {
		return os.Open(f.name)
	}
	return f.root.Open(f.name)
}

func (f File) ReadFile() ([]byte, error) {
	if f.root == nil {
		return os.ReadFile(f.name)
	}
	return f.root.ReadFile(f.name)
}

func (f File) Close() {
	if f.root != nil {
		_ = f.root.Close()
	}
}
