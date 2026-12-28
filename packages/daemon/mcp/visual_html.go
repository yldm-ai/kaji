//go:build !js

package mcp

import (
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"github.com/yldm-ai/kaji/packages/daemon/files"
	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/protocol"
	xhtml "golang.org/x/net/html"
)

// Limits on a published visual. A page stays within the size file.read returns as text, so every client can fetch it.
const (
	visualMaxBytes     = files.MaxEditableFileBytes
	visualMaxFiles     = 20
	visualMaxFileBytes = 8 << 20
)

var visualCSPMeta = `<meta http-equiv="Content-Security-Policy" content="` + html.EscapeString(protocol.VisualCSP) + `">`

// visualPage is a visual prepared for storage.
type visualPage struct {
	HTML []byte
	// Files is how many files of the workspace the page took in.
	Files int
}

const (
	visualTagOther uint8 = iota
	visualTagHead
	visualTagHTML
	visualTagBase
	visualTagMeta
	visualTagStyle
	visualTagInline
)

// rawStartTagKind classifies a start/self-closing tag directly from z.Raw()
// without mutating z.buf or allocating an html.Token, returning its kind and
// whether its attributes may require inlining (any style attribute or any
// media/external element).
func rawStartTagKind(raw []byte) (kind uint8, needInline bool) {
	if len(raw) < 4 || raw[0] != '<' {
		return visualTagOther, false
	}
	end := 1
name:
	for end < len(raw) {
		// Only these end a name in HTML. Any other control character belongs to it: a browser takes "<head\x01>" for an unknown element of the body, where it ignores the policy.
		switch raw[end] {
		case ' ', '\n', '\r', '\t', '\f', '/', '>':
			break name
		}
		end++
	}
	name := raw[1:end]
	attrs := raw[end:]
	hasStyleAttr := bytesHasFoldStyle(attrs)
	switch len(name) {
	case 3:
		if (name[0]|0x20) == 'i' && (name[1]|0x20) == 'm' && (name[2]|0x20) == 'g' {
			return visualTagInline, true
		}
	case 4:
		b0, b1, b2, b3 := name[0]|0x20, name[1]|0x20, name[2]|0x20, name[3]|0x20
		switch b0 {
		case 'h':
			if b1 == 'e' && b2 == 'a' && b3 == 'd' {
				return visualTagHead, hasStyleAttr
			}
			if b1 == 't' && b2 == 'm' && b3 == 'l' {
				return visualTagHTML, hasStyleAttr
			}
		case 'b':
			if b1 == 'a' && b2 == 's' && b3 == 'e' {
				return visualTagBase, false
			}
		case 'm':
			if b1 == 'e' && b2 == 't' && b3 == 'a' {
				return visualTagMeta, hasStyleAttr
			}
		case 'l':
			if b1 == 'i' && b2 == 'n' && b3 == 'k' {
				return visualTagInline, true
			}
		}
	case 5:
		b0, b1, b2, b3, b4 := name[0]|0x20, name[1]|0x20, name[2]|0x20, name[3]|0x20, name[4]|0x20
		switch b0 {
		case 's':
			if b1 == 't' && b2 == 'y' && b3 == 'l' && b4 == 'e' {
				return visualTagStyle, hasStyleAttr
			}
		case 'i':
			if (b1 == 'n' && b2 == 'p' && b3 == 'u' && b4 == 't') || (b1 == 'm' && b2 == 'a' && b3 == 'g' && b4 == 'e') {
				return visualTagInline, true
			}
		case 'v':
			if b1 == 'i' && b2 == 'd' && b3 == 'e' && b4 == 'o' {
				return visualTagInline, true
			}
		case 'a':
			if b1 == 'u' && b2 == 'd' && b3 == 'i' && b4 == 'o' {
				return visualTagInline, true
			}
		case 't':
			if b1 == 'r' && b2 == 'a' && b3 == 'c' && b4 == 'k' {
				return visualTagInline, true
			}
		case 'e':
			if b1 == 'm' && b2 == 'b' && b3 == 'e' && b4 == 'd' {
				return visualTagInline, true
			}
		}
	case 6:
		b0, b1, b2, b3, b4, b5 := name[0]|0x20, name[1]|0x20, name[2]|0x20, name[3]|0x20, name[4]|0x20, name[5]|0x20
		switch b0 {
		case 's':
			if (b1 == 'o' && b2 == 'u' && b3 == 'r' && b4 == 'c' && b5 == 'e') || (b1 == 'c' && b2 == 'r' && b3 == 'i' && b4 == 'p' && b5 == 't') {
				return visualTagInline, true
			}
		case 'i':
			if b1 == 'f' && b2 == 'r' && b3 == 'a' && b4 == 'm' && b5 == 'e' {
				return visualTagInline, true
			}
		case 'o':
			if b1 == 'b' && b2 == 'j' && b3 == 'e' && b4 == 'c' && b5 == 't' {
				return visualTagInline, true
			}
		}
	}
	return visualTagOther, hasStyleAttr
}

func bytesHasFoldStyle(b []byte) bool {
	for i := 0; i+5 <= len(b); i++ {
		if (b[i]|0x20) == 's' && (b[i+1]|0x20) == 't' && (b[i+2]|0x20) == 'y' && (b[i+3]|0x20) == 'l' && (b[i+4]|0x20) == 'e' {
			return true
		}
	}
	return false
}

func bytesHasNonSpace(b []byte) bool {
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\v' && c != '\f' {
				return true
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRune(b[i:])
		if !unicode.IsSpace(r) {
			return true
		}
		i += sz
	}
	return false
}

// buildVisualPage prepares a session's HTML for storage: it drops <base> and meta refreshes, takes the files under root that it shows or plays in as data: URIs so the visual survives the files moving, and injects the visual CSP. Relative paths resolve against cwd. Files in one of the shut folders are refused.
func buildVisualPage(src, root, cwd string, shut ...string) (visualPage, error) {
	if strings.TrimSpace(src) == "" {
		return visualPage{}, errors.New("html is required")
	}
	if cwd == "" {
		cwd = root
	}
	in := &visualInliner{root: root, cwd: cwd, shut: shut}
	page := make([]byte, 0, len(src)+len(visualCSPMeta))
	var rawScratch []byte
	// cspAt is where the CSP meta goes: after <head>, else after <html>, else after the doctype, else first. It never moves past markup the page renders or runs, as a meta CSP only guards what follows it; fixed records that such markup was seen.
	cspAt, headSeen, htmlSeen, fixed, style := 0, false, false, false, false
	z := xhtml.NewTokenizer(strings.NewReader(src))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			if err := z.Err(); err != io.EOF {
				return visualPage{}, err
			}
			break
		}
		raw := z.Raw()
		switch tt {
		case xhtml.DoctypeToken:
			page = append(page, raw...)
			if !fixed && !htmlSeen && !headSeen {
				cspAt = len(page)
			}
			continue
		case xhtml.CommentToken:
			page = append(page, raw...)
			continue
		case xhtml.TextToken:
			if style {
				cssText, _, err := in.css(string(raw))
				if err != nil {
					return visualPage{}, err
				}
				page = append(page, cssText...)
				if !fixed && strings.TrimSpace(cssText) != "" {
					fixed = true
				}
				continue
			}
			page = append(page, raw...)
			if !fixed && bytesHasNonSpace(raw) {
				fixed = true
			}
			continue
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
		default:
			page = append(page, raw...)
			fixed, style = true, false
			continue
		}
		kind, needInline := rawStartTagKind(raw)
		style = kind == visualTagStyle && tt == xhtml.StartTagToken
		switch {
		case kind == visualTagHead && !headSeen && !fixed:
			page = append(page, raw...)
			headSeen, cspAt = true, len(page)
			continue
		case kind == visualTagHTML && !htmlSeen && !headSeen && !fixed:
			page = append(page, raw...)
			htmlSeen, cspAt = true, len(page)
			continue
		}
		fixed = true
		switch kind {
		case visualTagBase:
			continue
		case visualTagMeta:
			rawScratch = append(rawScratch[:0], raw...)
			tok := z.Token()
			if strings.EqualFold(strings.TrimSpace(attr(tok, "http-equiv")), "refresh") {
				continue
			}
			if needInline {
				changed, err := in.inline(&tok)
				if err != nil {
					return visualPage{}, err
				}
				if changed {
					page = append(page, tok.String()...)
					continue
				}
			}
			page = append(page, rawScratch...)
			continue
		}
		if needInline {
			rawScratch = append(rawScratch[:0], raw...)
			tok := z.Token()
			changed, err := in.inline(&tok)
			if err != nil {
				return visualPage{}, err
			}
			if changed {
				page = append(page, tok.String()...)
				continue
			}
			page = append(page, rawScratch...)
			continue
		}
		page = append(page, raw...)
	}
	origLen := len(page)
	page = append(page, visualCSPMeta...)
	if cspAt < origLen {
		copy(page[cspAt+len(visualCSPMeta):], page[cspAt:origLen])
		copy(page[cspAt:], visualCSPMeta)
	}
	if len(page) > visualMaxBytes {
		return visualPage{}, fmt.Errorf("the visual is %d bytes with the files it shows; the limit is %d bytes", len(page), visualMaxBytes)
	}
	return visualPage{HTML: page, Files: in.count}, nil
}

func attr(tok xhtml.Token, key string) string {
	for _, a := range tok.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// visualInliner turns references to workspace files into data: URIs.
type visualInliner struct {
	root, cwd string
	shut      []string
	count     int
	bytes     int
}

// visualKinds are the kinds of files that an attribute of an element shows or plays.
var visualKinds = map[string][]string{
	"img src": {"image/"}, "input src": {"image/"}, "image href": {"image/"}, "image xlink:href": {"image/"},
	"source src": {"image/", "audio/", "video/"}, "video src": {"video/", "audio/"}, "audio src": {"audio/", "video/"},
	"video poster": {"image/"}, "track src": {"text/vtt"},
}

// visualParts say what to do instead for the files that a page cannot take in.
var visualParts = map[string]string{
	"script src": "put its code into a <script>", "link href": "put its rules into a <style>",
	"iframe src": "put its content into the page", "embed src": "put its content into the page", "object data": "put its content into the page",
}

// inline rewrites the references of tok that name local files, reporting whether there were any. A reference that would stay empty is an error, so that the agent hears of it.
func (in *visualInliner) inline(tok *xhtml.Token) (bool, error) {
	changed := false
	for i, a := range tok.Attr {
		key := a.Key
		if a.Namespace != "" {
			key = a.Namespace + ":" + key
		}
		val, did, err := a.Val, false, error(nil)
		switch name := tok.Data + " " + key; {
		case key == "style":
			val, did, err = in.css(a.Val)
		case name == "img srcset" || name == "source srcset":
			val, did, err = in.srcset(a.Val)
		case visualKinds[name] != nil:
			val, did, err = in.take(a.Val, visualKinds[name]...)
		case visualParts[name] != "":
			if name == "link href" && !strings.Contains(strings.ToLower(attr(*tok, "rel")), "stylesheet") {
				continue
			}
			if _, local := localFilePath(a.Val, in.cwd); local {
				err = fmt.Errorf("a visual takes in no %q: %s", a.Val, visualParts[name])
			}
		}
		if err != nil {
			return false, err
		}
		if did {
			tok.Attr[i].Val, changed = val, true
		}
	}
	return changed, nil
}

// srcset rewrites the local files of a list of pictures with their widths or densities.
func (in *visualInliner) srcset(list string) (string, bool, error) {
	var out []string
	changed := false
	for rest := list; ; {
		rest = strings.TrimLeft(rest, " \t\r\n\f,")
		if rest == "" {
			return strings.Join(out, ", "), changed, nil
		}
		src, more := rest, ""
		if i := strings.IndexAny(rest, " \t\r\n\f"); i >= 0 {
			src, more = rest[:i], rest[i:]
		}
		// An address may hold commas, one at its end divides it from the next.
		bare := strings.TrimRight(src, ",")
		size := ""
		if bare == src {
			size, rest, _ = strings.Cut(more, ",")
		} else {
			rest = more
		}
		val, did, err := in.take(bare, "image/")
		if err != nil {
			return "", false, err
		}
		changed = changed || did
		out = append(out, strings.TrimSpace(val+" "+strings.TrimSpace(size)))
	}
}

// css rewrites the local pictures and fonts of a stylesheet or of a style attribute.
func (in *visualInliner) css(sheet string) (string, bool, error) {
	var out strings.Builder
	changed, imports := false, false
	for lex := css.NewLexer(parse.NewInputString(sheet)); ; {
		kind, data := lex.Next()
		if kind == css.ErrorToken {
			if err := lex.Err(); err != io.EOF {
				return "", false, err
			}
			return out.String(), changed, nil
		}
		text := string(data)
		switch kind {
		case css.AtKeywordToken:
			imports = strings.EqualFold(text, "@import")
		case css.SemicolonToken:
			imports = false
		case css.StringToken, css.URLToken:
			if kind == css.StringToken && !imports {
				break
			}
			src := text
			if kind == css.URLToken {
				src = strings.TrimSpace(strings.TrimSuffix(text[len("url("):], ")"))
			}
			src = strings.Trim(src, `"'`)
			if _, local := localFilePath(src, in.cwd); !local {
				break
			}
			if imports {
				return "", false, fmt.Errorf("a visual takes in no %q: %s", src, visualParts["link href"])
			}
			if strings.Contains(src, `\`) {
				return "", false, fmt.Errorf("write the path %q without a backslash", src)
			}
			uri, _, err := in.take(src, "image/", "font/")
			if err != nil {
				return "", false, err
			}
			text, changed = `url("`+uri+`")`, true
		}
		out.WriteString(text)
	}
}

// take is the data: URI for src when it names a local file of one of the kinds, and src itself otherwise.
func (in *visualInliner) take(src string, kinds ...string) (string, bool, error) {
	path, local := localFilePath(src, in.cwd)
	if !local {
		return src, false, nil
	}
	for _, dir := range in.shut {
		if r, _, err := realpath.OpenIn(path, dir); err == nil {
			r.Close()
			return "", false, fmt.Errorf("file %q belongs to a group of bots", src)
		}
	}
	root, name, err := realpath.OpenIn(path, in.root)
	if link := (*realpath.LinkError)(nil); errors.As(err, &link) {
		return "", false, fmt.Errorf("file %q is outside the workspace", src)
	}
	if err != nil {
		return "", false, fmt.Errorf("file %q: %w", src, err)
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil {
		return "", false, fmt.Errorf("file %q: %w", src, err)
	}
	if !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("%q is not a file", src)
	}
	if in.count+1 > visualMaxFiles {
		return "", false, fmt.Errorf("a visual can take in at most %d files", visualMaxFiles)
	}
	if int64(in.bytes)+info.Size() > visualMaxFileBytes {
		return "", false, fmt.Errorf("the files of a visual exceed %d bytes", visualMaxFileBytes)
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return "", false, fmt.Errorf("file %q: %w", src, err)
	}
	mimeType := visualFileType(name, data)
	if !slices.ContainsFunc(kinds, func(kind string) bool { return strings.HasPrefix(mimeType, kind) }) {
		return "", false, fmt.Errorf("file %q is %s, which cannot be shown here", src, mimeType)
	}
	in.count++
	in.bytes += len(data)
	encLen := base64.StdEncoding.EncodedLen(len(data))
	const prefix = "data:"
	const mid = ";base64,"
	uriBuf := make([]byte, len(prefix)+len(mimeType)+len(mid)+encLen)
	off := copy(uriBuf, prefix)
	off += copy(uriBuf[off:], mimeType)
	off += copy(uriBuf[off:], mid)
	base64.StdEncoding.Encode(uriBuf[off:], data)
	return unsafe.String(unsafe.SliceData(uriBuf), len(uriBuf)), true, nil
}

// visualFileTypes are the types of files whose content does not say what they are, or says it too broadly.
var visualFileTypes = map[string]string{".svg": "image/svg+xml", ".avif": "image/avif", ".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".vtt": "text/vtt"}

func visualFileType(name string, data []byte) string {
	found, _, _ := strings.Cut(http.DetectContentType(data), ";")
	known := visualFileTypes[strings.ToLower(filepath.Ext(name))]
	if kind, _, _ := strings.Cut(found, "/"); known == "" || kind == "image" || kind == "audio" {
		return found
	}
	return known
}

// localFilePath resolves an address naming a local file (a relative or absolute path, or a file: URL) to an absolute path; remote, data: and other URLs are not local.
func localFilePath(src, cwd string) (string, bool) {
	s := strings.TrimSpace(src)
	if s == "" || strings.HasPrefix(s, "//") {
		return "", false
	}
	var p string
	switch {
	case filepath.IsAbs(s):
		p = s
	case strings.HasPrefix(strings.ToLower(s), "file:"):
		u, err := url.Parse(s)
		if err != nil || u.Path == "" {
			return "", false
		}
		p = filepath.FromSlash(u.Path)
	default:
		if u, err := url.Parse(s); err != nil || u.Scheme != "" {
			return "", false
		}
		if i := strings.IndexAny(s, "?#"); i >= 0 {
			s = s[:i]
		}
		unescaped, err := url.PathUnescape(s)
		if err != nil || unescaped == "" {
			return "", false
		}
		p = filepath.FromSlash(unescaped)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p), true
}
