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
	//
	// The tokenizer has to end comments, tags and attributes where a browser does, which one for XML or for a minifier does not: what it takes for a comment or a value may be markup that runs before the policy.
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
		start := len(page)
		page = append(page, z.Raw()...)
		switch tt {
		case xhtml.DoctypeToken:
			if !fixed && !htmlSeen && !headSeen {
				cspAt = len(page)
			}
			continue
		case xhtml.CommentToken:
			continue
		case xhtml.TextToken:
			if style {
				sheet, _, err := in.css(string(page[start:]))
				if err != nil {
					return visualPage{}, err
				}
				page = append(page[:start], sheet...)
			}
			// Any other white space, such as a no-break space, is text, with which a browser begins the body.
			fixed = fixed || len(bytes.Trim(page[start:], " \t\n\f\r")) > 0
			continue
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
		default:
			fixed, style = true, false
			continue
		}
		tok := z.Token()
		style = tok.Data == "style" && tt == xhtml.StartTagToken
		switch {
		case tok.Data == "head" && !headSeen && !fixed:
			headSeen, cspAt = true, len(page)
			continue
		case tok.Data == "html" && !htmlSeen && !headSeen && !fixed:
			htmlSeen, cspAt = true, len(page)
			continue
		}
		fixed = true
		if tok.Data == "base" || tok.Data == "meta" && strings.EqualFold(strings.TrimSpace(attr(tok, "http-equiv")), "refresh") {
			page = page[:start]
			continue
		}
		changed, err := in.inline(&tok)
		if err != nil {
			return visualPage{}, err
		}
		if changed {
			page = append(page[:start], tok.String()...)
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
