//go:build !windows

package realpath

import (
	"os"
	"path/filepath"
	"strings"
)

// maxLinks bounds the links followed for one path, like the limit of filepath.EvalSymlinks.
const maxLinks = 255

// Follow walks the clean path p from the root, one name after the other, as the system does when it opens p. What does not exist yet keeps its name, also behind a link, so the result is where a write would create it. Links in a circle lead nowhere, which is "".
func Follow(p string) string {
	if !filepath.IsAbs(p) {
		return p
	}
	links := 0
	done, todo := "/", p[1:]
	for todo != "" {
		var name string
		name, todo, _ = strings.Cut(todo, "/")
		switch name {
		case "", ".":
			continue
		case "..":
			done = filepath.Dir(done)
			continue
		}
		next := filepath.Join(done, name)
		target, err := os.Readlink(next)
		if err != nil {
			// No link, or nothing there yet.
			done = next
			continue
		}
		if links++; links > maxLinks {
			return ""
		}
		if filepath.IsAbs(target) {
			done = "/"
		}
		todo = target + "/" + todo
	}
	return done
}
