package main

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/webui"
)

// resolveWebUI returns the handler `kaji daemon run` serves its web UI with: assets from dir when set, else the build compiled in with -tags webui. A binary without one fetches the web app of its release, for which fetch is true and the handler nil. Both are empty when the web UI is off here; web_ui.enabled in config.yaml can turn it on as well. KAJI_WEB_UI_ENABLED and KAJI_WEB_UI_DIR stand in for the flags, as container deployments set them.
func resolveWebUI(enabled bool, dir string) (h http.Handler, fetch bool, err error) {
	if !enabled {
		if v := strings.TrimSpace(os.Getenv("KAJI_WEB_UI_ENABLED")); v != "" {
			on, err := strconv.ParseBool(v)
			if err != nil {
				return nil, false, errors.New("KAJI_WEB_UI_ENABLED must be true or false")
			}
			enabled = on
		}
	}
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("KAJI_WEB_UI_DIR"))
	}
	if !enabled && dir == "" {
		return nil, false, nil
	}
	if dir != "" {
		assets, err := webui.Dir(dir)
		if err != nil {
			return nil, false, err
		}
		return webui.Handler(assets), false, nil
	}
	assets, ok := embeddedWebUI()
	if !ok {
		return nil, true, nil
	}
	if err := webui.Validate(assets); err != nil {
		return nil, false, err
	}
	return webui.Handler(assets), false, nil
}
