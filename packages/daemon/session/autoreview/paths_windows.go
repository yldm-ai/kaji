package autoreview

import (
	"os"
	"path/filepath"
)

// maxLinks bounds the links to missing targets that are followed for one path.
const maxLinks = 255

// followLinks resolves the longest existing part of the clean path p, which also brings short and differently cased names into one form, and follows a link whose target does not exist yet by itself.
func followLinks(p string) string {
	links := 0
	rest, cur := "", p
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		if target, err := os.Readlink(cur); err == nil {
			if links++; links > maxLinks {
				return ""
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(cur), target)
			}
			cur = filepath.Clean(target)
			continue
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Join(cur, rest)
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}
