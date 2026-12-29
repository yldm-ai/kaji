//go:build !js

package mcp

import (
	"bytes"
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
	"unsafe"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	thtml "github.com/tdewolff/parse/v2/html"
	txml "github.com/tdewolff/parse/v2/xml"
	"github.com/yldm-ai/kaji/packages/daemon/files"
	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/protocol"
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

var styleAttrBytes = []byte("style")

type visualAttr struct {
	key      string
	rawVal   []byte
	valStart int
	valEnd   int
}

type visualAttrEdit struct {
	start int
	end   int
	val   string
}

func isInlineableVisualTag(tag string) bool {
	switch tag {
	case "img", "link", "input", "image", "video", "audio", "track", "embed", "source", "script", "iframe", "object":
		return true
	}
	return false
}

func unquoteHTMLAttr(raw []byte) string {
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') && raw[len(raw)-1] == raw[0] {
		raw = raw[1 : len(raw)-1]
	}
	s := string(raw)
	if strings.IndexByte(s, '&') >= 0 {
		return html.UnescapeString(s)
	}
	return s
}

func isRefreshMeta(attrs []visualAttr) bool {
	for _, a := range attrs {
		if a.key == "http-equiv" {
			return strings.EqualFold(strings.TrimSpace(unquoteHTMLAttr(a.rawVal)), "refresh")
		}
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
	// cspAt is where the CSP meta goes: after <head>, else after <html>, else after the doctype, else first. It never moves past markup the page renders or runs, as a meta CSP only guards what follows it; fixed records that such markup was seen.
	cspAt, headSeen, htmlSeen, fixed, inStyle := 0, false, false, false, false
	inp := parse.NewInputString(src)
	lex := thtml.NewLexer(inp)
	for {
		tokStart := inp.Offset()
		tt, data := lex.Next()
		if tt == thtml.ErrorToken {
			if err := lex.Err(); err != io.EOF {
				return visualPage{}, err
			}
			break
		}
		tokEnd := inp.Offset()
		switch tt {
		case thtml.DoctypeToken:
			page = append(page, src[tokStart:tokEnd]...)
			if !fixed && !htmlSeen && !headSeen {
				cspAt = len(page)
			}
		case thtml.CommentToken:
			page = append(page, src[tokStart:tokEnd]...)
		case thtml.TextToken:
			if inStyle {
				cssText, _, err := in.css(src[tokStart:tokEnd])
				if err != nil {
					return visualPage{}, err
				}
				page = append(page, cssText...)
				if !fixed && strings.TrimSpace(cssText) != "" {
					fixed = true
				}
				continue
			}
			page = append(page, src[tokStart:tokEnd]...)
			if !fixed && len(bytes.TrimSpace(data)) > 0 {
				fixed = true
			}
		case thtml.EndTagToken:
			page = append(page, src[tokStart:tokEnd]...)
			fixed, inStyle = true, false
		case thtml.SVGToken, thtml.MathToken, thtml.XMLToken:
			fixed, inStyle = true, false
			rewritten, err := in.inlineXML(src[tokStart:tokEnd])
			if err != nil {
				return visualPage{}, err
			}
			page = append(page, rewritten...)
		case thtml.StartTagToken:
			tagBytes := lex.Text()
			tagMayInline := isInlineableVisualTag(string(tagBytes))
			isMeta := string(tagBytes) == "meta"
			isBase := string(tagBytes) == "base"
			var attrsBuf [8]visualAttr
			attrs := attrsBuf[:0]
			hasStyle := false
			isVoid := false
			for {
				att, _ := lex.Next()
				if att == thtml.AttributeToken {
					if isBase {
						continue
					}
					keyBytes := lex.AttrKey()
					isStyleAttr := bytes.Equal(keyBytes, styleAttrBytes)
					if isStyleAttr {
						hasStyle = true
					}
					if tagMayInline || isMeta || isStyleAttr {
						valBytes := lex.AttrVal()
						valEnd := inp.Offset()
						attrs = append(attrs, visualAttr{
							key:      string(keyBytes),
							rawVal:   valBytes,
							valStart: valEnd - len(valBytes),
							valEnd:   valEnd,
						})
					}
					continue
				}
				if att == thtml.StartTagVoidToken {
					isVoid = true
				} else if att == thtml.ErrorToken {
					if err := lex.Err(); err != io.EOF {
						return visualPage{}, err
					}
				}
				break
			}
			tagEnd := inp.Offset()
			inStyle = string(tagBytes) == "style" && !isVoid
			switch {
			case string(tagBytes) == "head" && !headSeen && !fixed:
				page = append(page, src[tokStart:tagEnd]...)
				headSeen, cspAt = true, len(page)
				continue
			case string(tagBytes) == "html" && !htmlSeen && !headSeen && !fixed:
				page = append(page, src[tokStart:tagEnd]...)
				htmlSeen, cspAt = true, len(page)
				continue
			}
			fixed = true
			if isBase {
				continue
			}
			if isMeta && isRefreshMeta(attrs) {
				continue
			}
			if tagMayInline || hasStyle {
				var err error
				page, err = in.appendInlinedTag(page, src, tokStart, tagEnd, string(tagBytes), attrs)
				if err != nil {
					return visualPage{}, err
				}
				continue
			}
			page = append(page, src[tokStart:tagEnd]...)
		default:
			page = append(page, src[tokStart:tokEnd]...)
			fixed, inStyle = true, false
		}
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

func visualAttrValue(attrs []visualAttr, key string) string {
	for _, a := range attrs {
		if a.key == key {
			return unquoteHTMLAttr(a.rawVal)
		}
	}
	return ""
}

// appendInlinedTag rewrites local file references in attrs and appends the resulting start tag to dst.
func (in *visualInliner) appendInlinedTag(dst []byte, src string, tagStart, tagEnd int, tagName string, attrs []visualAttr) ([]byte, error) {
	var editsBuf [4]visualAttrEdit
	edits := editsBuf[:0]
	for _, a := range attrs {
		if len(a.rawVal) == 0 {
			continue
		}
		origVal := unquoteHTMLAttr(a.rawVal)
		val, did, err := origVal, false, error(nil)
		switch name := tagName + " " + a.key; {
		case a.key == "style":
			val, did, err = in.css(origVal)
		case name == "img srcset" || name == "source srcset":
			val, did, err = in.srcset(origVal)
		case visualKinds[name] != nil:
			val, did, err = in.take(origVal, visualKinds[name]...)
		case visualParts[name] != "":
			if name == "link href" && !strings.Contains(strings.ToLower(visualAttrValue(attrs, "rel")), "stylesheet") {
				continue
			}
			if _, local := localFilePath(origVal, in.cwd); local {
				err = fmt.Errorf("a visual takes in no %q: %s", origVal, visualParts[name])
			}
		}
		if err != nil {
			return nil, err
		}
		if did {
			edits = append(edits, visualAttrEdit{start: a.valStart, end: a.valEnd, val: val})
		}
	}
	if len(edits) == 0 {
		return append(dst, src[tagStart:tagEnd]...), nil
	}
	cursor := tagStart
	for _, ed := range edits {
		dst = append(dst, src[cursor:ed.start]...)
		dst = append(dst, '"')
		dst = append(dst, html.EscapeString(ed.val)...)
		dst = append(dst, '"')
		cursor = ed.end
	}
	return append(dst, src[cursor:tagEnd]...), nil
}

// inlineXML rewrites local references inside an embedded <svg>, <math>, or <xml> block using tdewolff/parse/v2/xml.
func (in *visualInliner) inlineXML(xmlSrc string) (string, error) {
	inp := parse.NewInputString(xmlSrc)
	lex := txml.NewLexer(inp)
	var out []byte
	copied := 0
	inStyle := false
	for {
		tokStart := inp.Offset()
		tt, _ := lex.Next()
		if tt == txml.ErrorToken {
			if err := lex.Err(); err != io.EOF {
				return "", err
			}
			break
		}
		tokEnd := inp.Offset()
		switch tt {
		case txml.TextToken:
			if inStyle {
				cssText, changed, err := in.css(xmlSrc[tokStart:tokEnd])
				if err != nil {
					return "", err
				}
				if changed {
					if out == nil {
						out = make([]byte, 0, len(xmlSrc)+len(cssText))
					}
					out = append(out, xmlSrc[copied:tokStart]...)
					out = append(out, cssText...)
					copied = tokEnd
				}
			}
		case txml.EndTagToken:
			inStyle = false
		case txml.StartTagToken:
			tagName := strings.ToLower(string(lex.Text()))
			tagMayInline := isInlineableVisualTag(tagName)
			var attrsBuf [8]visualAttr
			attrs := attrsBuf[:0]
			hasStyle := false
			isVoid := false
			for {
				att, _ := lex.Next()
				if att == txml.AttributeToken {
					key := strings.ToLower(string(lex.Text()))
					isStyleAttr := key == "style"
					if isStyleAttr {
						hasStyle = true
					}
					if tagMayInline || isStyleAttr {
						valBytes := lex.AttrVal()
						valEnd := inp.Offset()
						attrs = append(attrs, visualAttr{
							key:      key,
							rawVal:   valBytes,
							valStart: valEnd - len(valBytes),
							valEnd:   valEnd,
						})
					}
					continue
				}
				if att == txml.StartTagCloseVoidToken {
					isVoid = true
				} else if att == txml.ErrorToken {
					if err := lex.Err(); err != io.EOF {
						return "", err
					}
				}
				break
			}
			tagEnd := inp.Offset()
			inStyle = tagName == "style" && !isVoid
			if tagMayInline || hasStyle {
				if out == nil {
					var probe []byte
					var err error
					probe, err = in.appendInlinedTag(probe, xmlSrc, tokStart, tagEnd, tagName, attrs)
					if err != nil {
						return "", err
					}
					if string(probe) != xmlSrc[tokStart:tagEnd] {
						out = make([]byte, 0, len(xmlSrc)+len(probe))
						out = append(out, xmlSrc[copied:tokStart]...)
						out = append(out, probe...)
						copied = tagEnd
					}
				} else {
					out = append(out, xmlSrc[copied:tokStart]...)
					var err error
					out, err = in.appendInlinedTag(out, xmlSrc, tokStart, tagEnd, tagName, attrs)
					if err != nil {
						return "", err
					}
					copied = tagEnd
				}
			}
		}
	}
	if out == nil {
		return xmlSrc, nil
	}
	out = append(out, xmlSrc[copied:]...)
	return unsafe.String(unsafe.SliceData(out), len(out)), nil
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
