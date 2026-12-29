// Package chatpicture lays the messages of a conversation out as a page that becomes a picture.
package chatpicture

import (
	"bytes"
	"html"
	"strings"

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
var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.CJK), goldmark.WithRendererOptions(ghtml.WithHardWraps()))

// Page returns the HTML page of messages. It loads nothing: a picture that an answer links to would tell its server who reads it.
func Page(messages []Message, t Theme) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'"><meta name="viewport" content="width=device-width, initial-scale=1"><style>:root{--bg:`)
	for i, v := range []string{t.Background, t.Text, t.Muted, t.Bubble, t.BubbleText, t.Code, t.Line} {
		if i > 0 {
			b.WriteString([]string{";--text:", ";--muted:", ";--bubble:", ";--bubble-text:", ";--code:", ";--line:"}[i-1])
		}
		b.WriteString(v)
	}
	b.WriteString("}")
	b.WriteString(style)
	b.WriteString("</style><body>")
	for _, m := range messages {
		if m.User {
			b.WriteString(`<div class="user">`)
			b.WriteString(html.EscapeString(strings.TrimSpace(m.Text)))
			b.WriteString("</div>")
			continue
		}
		var out bytes.Buffer
		// Writing to a buffer does not fail, and goldmark reads any text.
		_ = markdown.Convert([]byte(m.Text), &out)
		b.WriteString(`<div class="answer">`)
		b.Write(out.Bytes())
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
