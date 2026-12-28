package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// The colours that a visual styles itself with, as CSS, in Kaji's own light and dark theme. A shared page has these: it goes to people who have no theme of the user's.
const (
	VisualLightColors = "--kaji-bg:#ffffffff;--kaji-surface:#f8f9fcff;--kaji-inset:#f9f9fcff;--kaji-text:#1b1d27ff;--kaji-muted:#555969ff;--kaji-accent:#5056c3ff;--kaji-border:#e4e5ebff;"
	VisualDarkColors  = "--kaji-bg:#15161aff;--kaji-surface:#1e1f25ff;--kaji-inset:#191a20ff;--kaji-text:#f1f2f5ff;--kaji-muted:#b5b7c4ff;--kaji-accent:#b1b4ffff;--kaji-border:#2b2c34ff;"
)

// visualAloneScript is what the app's script does for a page in a card, for one that stands on its own: data-theme follows the system, and kaji.prompt has no message box to write to.
const visualAloneScript = `(function(){var r=document.documentElement,q=matchMedia('(prefers-color-scheme: dark)');function t(){r.setAttribute('data-theme',q.matches?'dark':'light');}t();q.addEventListener('change',t);window.kaji={prompt:function(){}};})();`

// VisualFrameLinks keeps a press on a link from emptying a frame that may not leave its page, and scrolls to a place in the page itself. A frame made of text resolves such a link against the page around it.
const VisualFrameLinks = `document.addEventListener('click',function(e){var a=e.target&&e.target.closest?e.target.closest('a[href]'):null;if(!a)return;var h=a.getAttribute('href')||'';if(/^javascript:/i.test(h))return;e.preventDefault();if(h.charAt(0)!=='#')return;var t=h.length>1?document.getElementById(decodeURIComponent(h.slice(1))):document.documentElement;if(t)t.scrollIntoView();},true);`

// VisualCSPStart begins the policy that the daemon put into a visual, before everything the page renders or runs.
const VisualCSPStart = `<meta http-equiv="Content-Security-Policy"`

// VisualAlone is page with the colours light and dark in it, for a file, another program or a shared page, and with scripts of its own. In the app the colours come from the web view's script.
func VisualAlone(page, light, dark string, scripts ...string) string {
	head := `<meta name="viewport" content="width=device-width, initial-scale=1"><style>:root{color-scheme:light dark;background:var(--kaji-surface);color:var(--kaji-text);` + light + `}@media(prefers-color-scheme:dark){:root{` + dark + `}}</style><script>` + visualAloneScript + strings.Join(scripts, "") + `</script>`
	at := 0
	if i := strings.Index(page, VisualCSPStart); i >= 0 {
		if end := strings.IndexByte(page[i:], '>'); end >= 0 {
			at = i + end + 1
		}
	}
	return page[:at] + head + page[at:]
}

// VisualHash names the content of a visual's page.
func VisualHash(page string) string {
	sum := sha256.Sum256([]byte(page))
	return hex.EncodeToString(sum[:])
}
