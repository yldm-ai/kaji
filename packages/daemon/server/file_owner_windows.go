package server

import "io/fs"

// fileOwnedByOther is false on Windows, where each user has a folder for temporary files.
func fileOwnedByOther(fs.FileInfo) bool { return false }
