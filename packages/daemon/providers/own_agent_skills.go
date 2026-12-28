//go:build !js

package providers

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-agio/agent"
)

// kajiSkillsLimit bounds, in bytes, what the names and descriptions of skills take of each request.
const kajiSkillsLimit = 16 << 10

// skillFolders are the folders of a project and of a home directory that hold the skills agents share, the one that wins first.
var skillFolders = []string{".agents", ".claude"}

// kajiSkills returns the folders of the skills that a session in cwd has: those of the project, then the user's own, a name counting once. window is the size of the model's context in tokens, 0 when unknown, of which their descriptions take a twentieth at most. Those named in off are left out. more says where the skills are that found no room, "" when all did.
func kajiSkills(cwd, home string, window int64, off []string) (skills []string, more string) {
	room := kajiSkillsLimit
	if window > 0 {
		// A token is about four bytes.
		room = int(min(int64(room), window*4/20))
	}
	var full []string
	seen := map[string]bool{}
	add := func(root, within string) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			dir := filepath.Join(root, e.Name())
			if seen[e.Name()] || slices.Contains(off, e.Name()) || agent.CheckSkill(dir) != nil || within != "" && !leadsInto(within, filepath.Join(dir, agent.SkillFile)) {
				continue
			}
			seen[e.Name()] = true
			index := agent.SkillIndex([]string{dir})
			size := len(index) - max(strings.IndexByte(index, '\n'), 0)
			if size > room {
				if !slices.Contains(full, root) {
					full = append(full, root)
				}
				continue
			}
			room -= size
			skills = append(skills, dir)
		}
	}
	top := repositoryRoot(cwd)
	for dir := cwd; ; dir = filepath.Dir(dir) {
		for _, name := range skillFolders {
			// What a repository names goes to the model service, so a link out of it is not followed.
			add(filepath.Join(dir, name, "skills"), top)
		}
		if dir == top || dir == filepath.Dir(dir) {
			break
		}
	}
	if home != "" {
		for _, name := range append(slices.Clone(skillFolders), ".kaji") {
			add(filepath.Join(home, name, "skills"), "")
		}
	}
	if len(full) > 0 {
		more = "There are more skills than those listed, each a folder with a SKILL.md, in " + strings.Join(full, " and ") + ". Look there when none of the listed ones fits the work."
	}
	return skills, more
}

// leadsInto reports whether path, with its links followed, is inside dir.
func leadsInto(dir, path string) bool {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}
