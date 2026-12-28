package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// visualColors are the CSS variables that a visual styles itself with, in a stable order.
func visualColors(p core.Palette) [][2]string {
	hex := func(c core.Color) string { return fmt.Sprintf("#%08x", uint32(c)) }
	return [][2]string{
		{"--kaji-bg", hex(p.Background)},
		{"--kaji-surface", hex(p.Surface)},
		{"--kaji-inset", hex(p.Colors["inset"])},
		{"--kaji-text", hex(p.Text)},
		{"--kaji-muted", hex(p.TextMuted)},
		{"--kaji-accent", hex(p.Accent)},
		{"--kaji-border", hex(p.Colors["line"])},
	}
}

func visualVars(p core.Palette) string {
	var css strings.Builder
	for _, v := range visualColors(p) {
		css.WriteString(v[0] + ":" + v[1] + ";")
	}
	return css.String()
}

// standaloneVisual is page with Kaji's colours in it, for a file or another program, and with scripts of its own. In the app the colours come from the web view's script.
func standaloneVisual(page string, light, dark core.Palette, scripts ...string) string {
	return protocol.VisualAlone(page, visualVars(light), visualVars(dark), scripts...)
}

// browserVisual is a document that shows page in a browser under the limits of the card. A browser lets a page of its own go anywhere, to Kaji's pages on this computer as well, so the page stands in a frame with an origin of its own that may run scripts and nothing more: no windows, no way to another address, no forms and no dialogs. The frame inherits the policy around it, whatever the page itself says, and frames may load nothing under it.
func browserVisual(title, page string, light, dark core.Palette) string {
	title = html.EscapeString(title)
	page = html.EscapeString(standaloneVisual(page, light, dark, protocol.VisualFrameLinks))
	return `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="` + html.EscapeString(protocol.VisualCSP) + `"><meta name="viewport" content="width=device-width, initial-scale=1"><title>` + title + `</title><style>:root{color-scheme:light dark}body{margin:0}iframe{position:fixed;inset:0;width:100%;height:100%;border:0}</style></head><body><iframe sandbox="allow-scripts" referrerpolicy="no-referrer" title="` + title + `" srcdoc="` + page + `"></iframe></body></html>`
}

// writeBrowserVisual puts doc into dir under a name made of title, and takes away what lies there for a day: a browser has read its file by then. The same visual keeps its file.
func writeBrowserVisual(dir, title, doc string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	old, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, e := range old {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	sum := sha256.Sum256([]byte(doc))
	path := filepath.Join(dir, strings.TrimSuffix(visualFileName(title), ".html")+"-"+hex.EncodeToString(sum[:4])+".html")
	return path, os.WriteFile(path, []byte(doc), 0o600)
}
