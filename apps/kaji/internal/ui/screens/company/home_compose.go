package company

import (
	"path"
	"strings"
)

// slashed is a folder of a host with the separators of this app, which may run on another system than the host.
func slashed(folder string) string { return strings.ReplaceAll(folder, `\`, "/") }

// FolderName is the name of a host's folder.
func FolderName(folder string) string { return path.Base(slashed(folder)) }

// ParentFolder is where a host's folder lies.
func ParentFolder(folder string) string { return path.Dir(slashed(folder)) }

// ProjectPlace is a folder with the one it lies in, which tells projects apart where a whole path has no room.
func ProjectPlace(folder string) string {
	return path.Base(ParentFolder(folder)) + "/" + FolderName(folder)
}
