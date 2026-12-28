//go:build !js

package server

import (
	"fmt"
	"html"
	"net/http"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// webAppChanged serves the web app or stops doing so, as cfg and the options of the daemon say.
func (d *Daemon) webAppChanged(cfg protocol.DaemonConfig) {
	if d.webApp != nil {
		d.webApp.Turn(cfg.WebUI.Enabled || d.opts.WebUI)
	}
}

func (d *Daemon) webAppStatus() protocol.WebUIStatus {
	if d.webApp == nil {
		return protocol.WebUIStatus{State: protocol.WebUIReady, Version: Version}
	}
	return d.webApp.Status()
}

// handleWebApp answers for every path that is none of the daemon's own. Until the web app is there, a page says what it waits for.
func (d *Daemon) handleWebApp(w http.ResponseWriter, r *http.Request) {
	if h := d.webApp.Handler(); h != nil {
		h.ServeHTTP(w, r)
		return
	}
	d.handleIndex(w, r)
}

// webAppNote is what the daemon's own page says about the web app.
func (d *Daemon) webAppNote() string {
	s := d.webAppStatus()
	switch s.State {
	case protocol.WebUIFetching:
		return "<p>Kaji is looking for the web app of its release. Load this page again in a moment.</p>"
	case protocol.WebUIMissing:
		return fmt.Sprintf("<p>No web app here: %s.</p>", html.EscapeString(s.Error)) + webAppBuilds
	case protocol.WebUIFailed:
		return fmt.Sprintf("<p>The web app is not here yet, and Kaji keeps looking for it: %s.</p>", html.EscapeString(s.Error))
	}
	return "<p>This daemon serves no web app.</p>" + webAppBuilds
}

// webAppBuilds says where a web app comes from, since the official releases have none.
const webAppBuilds = "<p><code>kaji daemon run --web-ui-dir FOLDER</code> serves a build of the web app at this address, and the Docker image has one built in.</p>"
