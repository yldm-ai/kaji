//go:build !js && !ios && !android

package localdaemon

import (
	"os"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/media/kiln"
)

// LinkStage shows the daemon of h the renderer of films, when this app comes with one, as Kaji Studio does. The daemon can be another client's, or a release it updated itself to, and neither has one beside it.
func LinkStage(h *Handle) error {
	cli := BundledCLI()
	if cli == "" {
		return nil
	}
	home, err := config.ResolveHomeDir(h.Home())
	if err != nil {
		return err
	}
	return linkStage(home, filepath.Dir(cli))
}

func linkStage(home, dir string) error {
	stage := filepath.Join(dir, "kaji-stage")
	if matches, _ := filepath.Glob(filepath.Join(dir, "*.kaji-stage")); len(matches) > 0 {
		stage = matches[0]
	}
	link := kiln.StageLink(home)
	if have, err := os.Readlink(link); !isExecutable(stage) || err == nil && have == stage {
		return nil
	}
	next := link + ".next"
	_ = os.Remove(next)
	if err := os.Symlink(stage, next); err != nil {
		return err
	}
	return os.Rename(next, link)
}
