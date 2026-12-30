package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/packages/daemon/release/webui"
)

// resolveWebUI returns what `kaji daemon run` serves its web UI with: assets from dir when set, else the build compiled in with -tags webui. A binary without one fetches the web app of its release. It is empty when the web UI is off here; web_ui.enabled in config.yaml can turn it on as well. KAJI_WEB_UI_ENABLED and KAJI_WEB_UI_DIR stand in for the flags, as container deployments set them.
func resolveWebUI(enabled bool, dir string) (daemoncmd.WebUI, error) {
	if !enabled {
		if v := strings.TrimSpace(os.Getenv("KAJI_WEB_UI_ENABLED")); v != "" {
			on, err := strconv.ParseBool(v)
			if err != nil {
				return daemoncmd.WebUI{}, errors.New("KAJI_WEB_UI_ENABLED must be true or false")
			}
			enabled = on
		}
	}
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("KAJI_WEB_UI_DIR"))
	}
	if !enabled && dir == "" {
		return daemoncmd.WebUI{}, nil
	}
	if dir != "" {
		dir, err := filepath.Abs(dir)
		if err != nil {
			return daemoncmd.WebUI{}, err
		}
		assets, err := webui.Dir(dir)
		if err != nil {
			return daemoncmd.WebUI{}, err
		}
		return daemoncmd.WebUI{Handler: webui.Handler(assets), Dir: dir}, nil
	}
	assets, ok := embeddedWebUI()
	if !ok {
		return daemoncmd.WebUI{Fetch: true}, nil
	}
	if err := webui.Validate(assets); err != nil {
		return daemoncmd.WebUI{}, err
	}
	return daemoncmd.WebUI{Handler: webui.Handler(assets)}, nil
}
