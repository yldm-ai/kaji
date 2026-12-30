package design

import (
	"crypto/rand"
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	previewOuterPrefix = `<!doctype html><meta name="referrer" content="no-referrer"><style>body{margin:0}iframe{display:block;width:100%;height:100vh;border:0;background:#fff}</style><script>addEventListener("message",e=>{if(e.source===frames[0] && typeof e.data==="string" && e.data.length<=500)window.nsgo.postMessage(e.data)})</script><iframe sandbox="allow-scripts" srcdoc="`
	previewOuterSuffix = `"></iframe>`
)

// Pre-escaped static srcdoc prefixes avoid concatenating and re-escaping constant markup on every Preview call.
var (
	// Without a base of its own, a srcdoc frame resolves "#section" against the page around it and loads that page in place of the design. The base precedes the policy, which forbids any other.
	previewInteractiveEscapedPrefix = html.EscapeString(
		`<!doctype html><meta charset="utf-8"><base href="about:srcdoc"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; base-uri 'none'; form-action 'none'">` +
			// A link to another page would replace the prototype with a blank one.
			`<script>
addEventListener("click", e => {
  const link = e.composedPath().find(n => n instanceof Element && n.localName === "a" && n.hasAttribute("href"));
  if (link && !/^\s*(#|javascript:)/i.test(link.getAttribute("href"))) e.preventDefault();
}, true);
</script>`,
	)
	previewPickerEscapedPart1 = html.EscapeString(`<!doctype html><meta charset="utf-8"><base href="about:srcdoc"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'nonce-`)
	previewPickerEscapedPart2 = html.EscapeString(`'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; base-uri 'none'; form-action 'none'"><script nonce="`)
	previewPickerEscapedPart3 = html.EscapeString(`">
addEventListener("DOMContentLoaded", () => parent.postMessage("picker-ready", "*"));
document.addEventListener("mouseover", e => {
  if (e.target instanceof Element) {
    document.querySelector("[data-kaji-hover]")?.removeAttribute("data-kaji-hover");
    e.target.setAttribute("data-kaji-hover", "");
  }
});
document.addEventListener("click", e => {
  e.preventDefault();
  const el = e.target;
  if (!(el instanceof Element)) return;
  const path = [];
  for (let node = el; node && path.length < 5; node = node.parentElement) {
    path.unshift(node.localName + (node.id ? "#" + CSS.escape(node.id) : ":nth-child(" + (Array.prototype.indexOf.call(node.parentElement?.children || [], node) + 1) + ")"));
    if (node.id) break;
  }
  const text = el.getAttribute("aria-label") || el.getAttribute("alt") || el.textContent || "";
  parent.postMessage((path.join(" > ") + " • " + text.trim().slice(0,100)).slice(0,500), "*");
}, true);
</script><style>[data-kaji-hover]{outline:2px solid #6366f1!important;outline-offset:-2px;cursor:crosshair!important}</style>`)
)

// htmlEscaper matches html.EscapeString while writing directly into a pre-sized strings.Builder.
var htmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"'", "&#39;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&#34;",
)

// Preview isolates a standalone export in an opaque frame. By default only our picker can execute. The user explicitly enables prototype scripts for the current file.
func Preview(source string, interactive bool) string {
	// Exact escaped byte count via stdlib SIMD strings.Count so strings.Builder allocates once.
	srcLen := len(source) +
		4*(strings.Count(source, "&")+strings.Count(source, "'")+strings.Count(source, `"`)) +
		3*(strings.Count(source, "<")+strings.Count(source, ">"))
	var b strings.Builder
	if interactive {
		b.Grow(len(previewOuterPrefix) + len(previewInteractiveEscapedPrefix) + srcLen + len(previewOuterSuffix))
		b.WriteString(previewOuterPrefix)
		b.WriteString(previewInteractiveEscapedPrefix)
	} else {
		nonce := rand.Text() // Base32 A-Z2-7 needs no HTML escaping.
		b.Grow(len(previewOuterPrefix) + len(previewPickerEscapedPart1) + len(previewPickerEscapedPart2) + len(previewPickerEscapedPart3) + 2*len(nonce) + srcLen + len(previewOuterSuffix))
		b.WriteString(previewOuterPrefix)
		b.WriteString(previewPickerEscapedPart1)
		b.WriteString(nonce)
		b.WriteString(previewPickerEscapedPart2)
		b.WriteString(nonce)
		b.WriteString(previewPickerEscapedPart3)
	}
	_, _ = htmlEscaper.WriteString(&b, source)
	b.WriteString(previewOuterSuffix)
	return b.String()
}

// ElementHint is display-only until the user explicitly asks for a revision.
func ElementHint(msg string) string {
	if msg == "" {
		return ""
	}
	// Single-pass UTF-8 validity, rune-count bound (<= 500), and already-normalized check.
	clean := msg[0] != ' ' && msg[len(msg)-1] != ' '
	prevSpace := false
	runes := 0
	asciiOnly := true
	for i := 0; i < len(msg); {
		c := msg[i]
		if c < utf8.RuneSelf {
			runes++
			if runes > 500 {
				return ""
			}
			if clean {
				if c == ' ' {
					if prevSpace {
						clean = false
					} else {
						prevSpace = true
					}
				} else if c < ' ' {
					clean = false
				} else {
					prevSpace = false
				}
			}
			i++
			continue
		}
		asciiOnly = false
		r, size := utf8.DecodeRuneInString(msg[i:])
		if r == utf8.RuneError && size == 1 {
			return ""
		}
		runes++
		if runes > 500 {
			return ""
		}
		if clean {
			if unicode.IsSpace(r) {
				clean = false
			} else {
				prevSpace = false
			}
		}
		i += size
	}
	if clean {
		return msg
	}
	var stackBuf [512]byte
	var out []byte
	if len(msg) <= len(stackBuf) {
		out = stackBuf[:0]
	} else {
		out = make([]byte, 0, len(msg))
	}
	pendingSpace := false
	started := false
	if asciiOnly {
		for i := 0; i < len(msg); i++ {
			c := msg[i]
			if c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r' {
				if started {
					pendingSpace = true
				}
				continue
			}
			if pendingSpace {
				out = append(out, ' ')
				pendingSpace = false
			}
			out = append(out, c)
			started = true
		}
	} else {
		for _, r := range msg {
			if unicode.IsSpace(r) {
				if started {
					pendingSpace = true
				}
				continue
			}
			if pendingSpace {
				out = append(out, ' ')
				pendingSpace = false
			}
			out = utf8.AppendRune(out, r)
			started = true
		}
	}
	return string(out)
}
