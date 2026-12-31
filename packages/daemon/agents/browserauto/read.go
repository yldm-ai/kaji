package browserauto

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/strikethrough"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxPageChars is how much of a page's text ReadScript takes.
const maxPageChars = 1_000_000

// Page is ReadScript's result: the shown content of a page as plain HTML.
type Page struct {
	OK        bool   `json:"ok"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	HTML      string `json:"html"`
	Truncated bool   `json:"truncated"`
}

const (
	readScriptPart1 = `(() => {
  const wanted = `
	readScriptPart2 = `;
  if (`
	readScriptPart3 = ` && (!wanted || !wanted.isConnected)) return { ok: false };
  const whole = `
	readScriptPart4 = `;
  const plain = document.implementation.createHTMLDocument('');
  const skipped = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'SVG', 'CANVAS', 'HEAD', 'LINK', 'META', 'OBJECT', 'EMBED', 'AUDIO', 'VIDEO']);
  const around = 'nav, aside, footer, [role="navigation"], [role="complementary"], [role="contentinfo"], [role="search"]';
  const kept = ['alt', 'title', 'class', 'colspan', 'rowspan', 'start'];
  const textOf = (el) => (el && el.innerText || '').trim().length;
  let root = wanted;
  if (!root && !whole) {
    root = document.querySelector('main, [role="main"]');
    const articles = document.querySelectorAll('article');
    if (textOf(root) < 200) root = articles.length === 1 && textOf(articles[0]) >= 200 ? articles[0] : null;
  }
  // A page that names no main content is read without what stands around it.
  const drop = !root && !whole;
  root = root || document.body;
  let left = `
	readScriptPart5 = `, truncated = false;
  const address = (value, base) => { try { const u = new URL(value, base); return /^(https?|mailto|tel|file):$/.test(u.protocol) ? u.href : ''; } catch (e) { return ''; } };
  const copyAll = (nodes, into) => { for (const n of nodes) copy(n, into); };
  const copy = (node, into) => {
    if (left <= 0) { truncated = true; return; }
    if (node.nodeType === 3) {
      const text = node.data.slice(0, left);
      truncated = truncated || text.length < node.data.length;
      left -= text.length;
      into.appendChild(plain.createTextNode(text));
      return;
    }
    if (node.nodeType !== 1) return;
    const tag = node.tagName.toUpperCase();
    if (skipped.has(tag) || (drop && node.matches(around))) return;
    const view = node.ownerDocument.defaultView || window;
    const style = view.getComputedStyle(node);
    if (style.display === 'none' || style.visibility === 'hidden') return;
    if (tag === 'IFRAME') {
      let inner = null;
      try { inner = node.contentDocument && node.contentDocument.body; } catch (e) {}
      if (inner) copyAll(inner.childNodes, into.appendChild(plain.createElement('div')));
      return;
    }
    if (tag === 'SLOT') { const given = node.assignedNodes(); copyAll(given.length ? given : node.childNodes, into); return; }
    // Elements of the page's own are boxes.
    const out = plain.createElement(tag.includes('-') || tag === 'BODY' ? (style.display.startsWith('inline') ? 'span' : 'div') : tag);
    for (const name of kept) if (node.hasAttribute(name)) out.setAttribute(name, node.getAttribute(name));
    for (const name of ['href', 'src']) {
      const full = node.hasAttribute(name) ? address(node.getAttribute(name), node.baseURI) : '';
      if (full) out.setAttribute(name, full);
    }
    if (tag === 'IMG' && !out.hasAttribute('src')) { if (node.alt) into.appendChild(plain.createTextNode(node.alt)); return; }
    into.appendChild(out);
    copyAll(node.shadowRoot ? node.shadowRoot.childNodes : node.childNodes, out);
  };
  const holder = plain.createElement('div');
  if (root) copy(root, holder);
  return { ok: true, url: location.href, title: document.title, html: holder.innerHTML, truncated };
})()`
)

// ReadScript copies what the page shows into plain HTML with full addresses, without scripts, styles, hidden elements and pictures that are inline data. It takes the ref's element when given, else the main content, or with whole all of the page. The page itself is not changed.
func ReadScript(resolveExpr string, whole bool) string {
	hasRef := "false"
	elementExpr := "null"
	if resolveExpr != "" {
		hasRef = "true"
		elementExpr = resolveExpr
	}
	var numBuf [24]byte
	var b strings.Builder
	b.Grow(len(readScriptPart1) + len(elementExpr) + len(readScriptPart2) + len(hasRef) +
		len(readScriptPart3) + 5 + len(readScriptPart4) + 12 + len(readScriptPart5))
	b.WriteString(readScriptPart1)
	b.WriteString(elementExpr)
	b.WriteString(readScriptPart2)
	b.WriteString(hasRef)
	b.WriteString(readScriptPart3)
	b.Write(strconv.AppendBool(numBuf[:0], whole))
	b.WriteString(readScriptPart4)
	b.Write(strconv.AppendInt(numBuf[:0], maxPageChars, 10))
	b.WriteString(readScriptPart5)
	return b.String()
}

var markdownConverterPool = sync.Pool{
	New: func() any {
		return converter.NewConverter(converter.WithPlugins(
			base.NewBasePlugin(),
			commonmark.NewCommonmarkPlugin(),
			strikethrough.NewStrikethroughPlugin(),
			table.NewTablePlugin(),
		))
	},
}

// Markdown is the page as Markdown with tables, fenced code and strikethrough.
func (p Page) Markdown() (string, error) {
	conv := markdownConverterPool.Get().(*converter.Converter)
	defer markdownConverterPool.Put(conv)
	md, err := conv.ConvertString(p.HTML)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(md), nil
}

// MarkdownPart returns the part of md from character offset on that one browser_read returns, how many characters md has, and where the next part starts, 0 when there is none. A part ends with a line where it can.
func MarkdownPart(md string, offset int) (part string, length, next int) {
	if offset < 0 {
		offset = 0
	}
	maxEnd := offset + protocol.BrowserReadMaxChars
	halfEnd := offset + protocol.BrowserReadMaxChars/2
	startByte := -1
	endByte := -1
	nlByte := -1
	nlRune := 0
	runeIdx := 0
	for i := 0; i < len(md); {
		if runeIdx == offset {
			startByte = i
		}
		if runeIdx == maxEnd {
			endByte = i
			length = runeIdx + utf8.RuneCountInString(md[i:])
			break
		}
		b := md[i]
		if b < utf8.RuneSelf {
			if b == '\n' && runeIdx >= halfEnd {
				nlByte = i + 1
				nlRune = runeIdx + 1
			}
			i++
		} else {
			_, size := utf8.DecodeRuneInString(md[i:])
			i += size
		}
		runeIdx++
	}
	if endByte < 0 {
		length = runeIdx
		if startByte < 0 {
			return "", length, 0
		}
		return md[startByte:], length, 0
	}
	if maxEnd >= length {
		return md[startByte:], length, 0
	}
	if nlRune > 0 {
		return md[startByte:nlByte], length, nlRune
	}
	return md[startByte:endByte], length, maxEnd
}
