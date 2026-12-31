//go:build !unix && !js

package server

import "io/fs"

// ownerUID knows no owner: only the shared folders of Unix need it.
func ownerUID(fs.FileInfo) (uid int, known bool) { return 0, false }
