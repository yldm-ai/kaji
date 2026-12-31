package protocol

import (
	"path/filepath"
	"strings"
)

// IsWindowsPath reports whether p is an absolute path of a Windows computer, whatever this one runs.
func IsWindowsPath(p string) bool {
	if len(p) >= 2 && p[0] == '\\' && p[1] == '\\' {
		return true
	}
	return len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// PathName is the last element of a path on the daemon's computer, which can run another system than this one. In a path that is no Windows path a backslash is part of the name.
func PathName(p string) string {
	if !IsWindowsPath(p) {
		return filepath.Base(p)
	}
	trimmed := strings.TrimRight(p[2:], `\/`)
	if trimmed == "" {
		return `\`
	}
	return trimmed[strings.LastIndexAny(trimmed, `\/`)+1:]
}
