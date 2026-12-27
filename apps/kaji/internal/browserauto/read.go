package browserauto

import (
	"fmt"
	"strings"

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

// ReadScript copies what the page shows into plain HTML with full addresses, without scripts, styles, hidden elements and pictures that are inline data. It takes the ref's element when given, else the main content, or with whole all of the page. The page itself is not changed.
func ReadScript(resolveExpr string, whole bool) string {
	elementExpr := "null"
	if resolveExpr != "" {
		elementExpr = resolveExpr
	}
	return fmt.Sprintf(`(() => {
  const wanted = %s;
  if (%t && (!wanted || !wanted.isConnected)) return { ok: false };
  const whole = %t;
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
  let left = %d, truncated = false;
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
})()`, elementExpr, resolveExpr != "", whole, maxPageChars)
}

// Markdown is the page as Markdown with tables, fenced code and strikethrough.
func (p Page) Markdown() (string, error) {
	conv := converter.NewConverter(converter.WithPlugins(
		base.NewBasePlugin(),
		commonmark.NewCommonmarkPlugin(),
		strikethrough.NewStrikethroughPlugin(),
		table.NewTablePlugin(),
	))
	md, err := conv.ConvertString(p.HTML)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(md), nil
}

// MarkdownPart returns the part of md from character offset on that one browser_read returns, how many characters md has, and where the next part starts, 0 when there is none. A part ends with a line where it can.
func MarkdownPart(md string, offset int) (part string, length, next int) {
	runes := []rune(md)
	length = len(runes)
	if offset >= length {
		return "", length, 0
	}
	end := offset + protocol.BrowserReadMaxChars
	if end >= length {
		return string(runes[offset:]), length, 0
	}
	for i := end; i > offset+protocol.BrowserReadMaxChars/2; i-- {
		if runes[i-1] == '\n' {
			end = i
			break
		}
	}
	return string(runes[offset:end]), length, end
}
