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

// visualAloneScript is what visualScript does for a page in the app, for one that stands on its own: data-theme follows the system, and kaji.prompt has no message box to write to.
const visualAloneScript = `(function(){var r=document.documentElement,q=matchMedia('(prefers-color-scheme: dark)');function t(){r.setAttribute('data-theme',q.matches?'dark':'light');}t();q.addEventListener('change',t);window.kaji={prompt:function(){}};})();`

// visualCSPStart begins the policy that the daemon put into the page, before everything the page renders or runs.
const visualCSPStart = `<meta http-equiv="Content-Security-Policy"`

// standaloneVisual is page with Kaji's colours in it, for a file or another program, and with scripts of its own. In the app the colours come from the web view's script.
func standaloneVisual(page string, light, dark core.Palette, scripts ...string) string {
	head := `<meta name="viewport" content="width=device-width, initial-scale=1"><style>:root{color-scheme:light dark;background:var(--kaji-surface);color:var(--kaji-text);` + visualVars(light) + `}@media(prefers-color-scheme:dark){:root{` + visualVars(dark) + `}}</style><script>` + visualAloneScript + strings.Join(scripts, "") + `</script>`
	at := 0
	if i := strings.Index(page, visualCSPStart); i >= 0 {
		if end := strings.IndexByte(page[i:], '>'); end >= 0 {
			at = i + end + 1
		}
	}
	return page[:at] + head + page[at:]
}

// visualFrameLinks keeps a press on a link from emptying the frame, which may not leave its page, and scrolls to a place in the page itself. A frame made of text resolves such a link against the page around it.
const visualFrameLinks = `document.addEventListener('click',function(e){var a=e.target&&e.target.closest?e.target.closest('a[href]'):null;if(!a)return;var h=a.getAttribute('href')||'';if(/^javascript:/i.test(h))return;e.preventDefault();if(h.charAt(0)!=='#')return;var t=h.length>1?document.getElementById(decodeURIComponent(h.slice(1))):document.documentElement;if(t)t.scrollIntoView();},true);`

// browserVisual is a document that shows page in a browser under the limits of the card. A browser lets a page of its own go anywhere, to Kaji's pages on this computer as well, so the page stands in a frame with an origin of its own that may run scripts and nothing more: no windows, no way to another address, no forms and no dialogs. The frame inherits the policy around it, whatever the page itself says, and frames may load nothing under it.
func browserVisual(title, page string, light, dark core.Palette) string {
	title = html.EscapeString(title)
	page = html.EscapeString(standaloneVisual(page, light, dark, visualFrameLinks))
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
