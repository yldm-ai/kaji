//go:build !js

package realpath

import (
	"os"
	"path/filepath"
)

// ReadInRepository reads name, a file that a project keeps for its tools in dir. A link on the way may lead anywhere in the repository that dir belongs to, but not out of it: the file comes with the repository, and what is read of it is shown to everybody who may look at the project.
func ReadInRepository(dir, name string) ([]byte, error) {
	root, name, err := openInRepository(dir, name)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(name)
}

// StatInRepository tells about the file that ReadInRepository reads.
func StatInRepository(dir, name string) (os.FileInfo, error) {
	root, name, err := openInRepository(dir, name)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Stat(name)
}

func openInRepository(dir, name string) (*os.Root, string, error) {
	return OpenIn(filepath.Join(dir, filepath.FromSlash(name)), dir, repository(dir))
}

// repository is the closest folder at or above dir that holds .git, or dir itself outside of a repository.
func repository(dir string) string {
	for at := dir; ; {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			return at
		}
		parent := filepath.Dir(at)
		if parent == at {
			return dir
		}
		at = parent
	}
}
