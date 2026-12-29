// Package chatpicture lays the messages of a conversation out as a page that becomes a picture.
package chatpicture

import (
	"strings"
	"sync"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	ghtml "github.com/yuin/goldmark/renderer/html"
)

// Message is one message of the page.
type Message struct {
	// User is whether the user wrote it. The others are an agent's, in Markdown.
	User bool
	Text string
}

// Theme is the page's colors as CSS writes them.
type Theme struct {
	Background, Text, Muted, Bubble, BubbleText, Code, Line string
}

// markdown leaves out HTML and the addresses of scripts, which goldmark does unless told otherwise.
var (
	markdown = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.CJK), goldmark.WithRendererOptions(ghtml.WithHardWraps()))

	// htmlEscaper matches html.EscapeString while writing directly into a strings.Builder.
	htmlEscaper = strings.NewReplacer(
		"&", "&amp;",
		"'", "&#39;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&#34;",
	)

	mdInputPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 2048)
			return &b
		},
	}
)

const pageHeadPrefix = `<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'"><meta name="viewport" content="width=device-width, initial-scale=1"><style>:root{--bg:`

// Page returns the HTML page of messages. It loads nothing: a picture that an answer links to would tell its server who reads it.
func Page(messages []Message, t Theme) string {
	est := len(pageHeadPrefix) + len(style) + 96 +
		len(t.Background) + len(t.Text) + len(t.Muted) + len(t.Bubble) + len(t.BubbleText) + len(t.Code) + len(t.Line)
	hasAssistant := false
	for _, m := range messages {
		est += len(m.Text) + len(m.Text)/4 + 32
		if !m.User {
			hasAssistant = true
		}
	}
	var b strings.Builder
	b.Grow(est)
	b.WriteString(pageHeadPrefix)
	b.WriteString(t.Background)
	b.WriteString(";--text:")
	b.WriteString(t.Text)
	b.WriteString(";--muted:")
	b.WriteString(t.Muted)
	b.WriteString(";--bubble:")
	b.WriteString(t.Bubble)
	b.WriteString(";--bubble-text:")
	b.WriteString(t.BubbleText)
	b.WriteString(";--code:")
	b.WriteString(t.Code)
	b.WriteString(";--line:")
	b.WriteString(t.Line)
	b.WriteByte('}')
	b.WriteString(style)
	b.WriteString("</style><body>")

	var srcPtr *[]byte
	var src []byte
	if hasAssistant {
		srcPtr = mdInputPool.Get().(*[]byte)
		src = *srcPtr
		defer func() {
			if cap(src) <= 1<<20 {
				*srcPtr = src[:0]
				mdInputPool.Put(srcPtr)
			}
		}()
	}

	for _, m := range messages {
		if m.User {
			b.WriteString(`<div class="user">`)
			trimmed := strings.TrimSpace(m.Text)
			if !strings.ContainsAny(trimmed, "&'<>\"") {
				b.WriteString(trimmed)
			} else {
				_, _ = htmlEscaper.WriteString(&b, trimmed)
			}
			b.WriteString("</div>")
			continue
		}
		src = append(src[:0], m.Text...)
		b.WriteString(`<div class="answer">`)
		// Writing to a strings.Builder does not fail, and goldmark reads any text.
		_ = markdown.Convert(src, &b)
		b.WriteString("</div>")
	}
	return b.String()
}

const style = `
*{box-sizing:border-box}
html{background:var(--bg)}
body{margin:0;padding:24px;display:flex;flex-direction:column;gap:16px;color:var(--text);font:14px/1.6 system-ui,sans-serif;overflow-wrap:anywhere;-webkit-text-size-adjust:none}
.user{align-self:flex-end;max-width:85%;padding:8px 14px;border-radius:14px;background:var(--bubble);color:var(--bubble-text);white-space:pre-wrap}
.answer>:first-child{margin-top:0}
.answer>:last-child{margin-bottom:0}
p,ul,ol,pre,blockquote,table{margin:0 0 10px}
h1,h2,h3,h4,h5,h6{margin:16px 0 8px;line-height:1.35}
h1{font-size:19px}h2{font-size:17px}h3{font-size:15px}h4,h5,h6{font-size:14px}
ul,ol{padding-left:22px}
li>ul,li>ol{margin-bottom:0}
code{font:12.5px/1.5 ui-monospace,monospace;background:var(--code);border-radius:5px;padding:1px 5px}
li:has(>input){list-style:none;margin-left:-20px}
pre{tab-size:4;background:var(--code);border-radius:8px;padding:10px 12px;white-space:pre-wrap}
pre code{background:none;padding:0}
blockquote{padding-left:12px;border-left:3px solid var(--line);color:var(--muted)}
table{border-collapse:collapse}
th,td{border:1px solid var(--line);padding:5px 9px;text-align:left}
hr{border:0;border-top:1px solid var(--line);margin:16px 0}
a{color:inherit;pointer-events:none}
img{display:none}
`
