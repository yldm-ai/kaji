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

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/workspace/files"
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

var (
	refreshBytes    = []byte("refresh")
	stylesheetBytes = []byte("stylesheet")
	atImportBytes   = []byte("@import")
	urlParenBytes   = []byte("url(")
	styleAttrBytes  = []byte("style")
)

type visualTagKind uint8

const (
	tagOther visualTagKind = iota
	tagMeta
	tagImg
	tagInput
	tagImage
	tagSource
	tagVideo
	tagAudio
	tagTrack
	tagScript
	tagLink
	tagIframe
	tagEmbed
	tagObject
)

func classifyVisualTag(name []byte) visualTagKind {
	switch string(name) {
	case "meta":
		return tagMeta
	case "img":
		return tagImg
	case "input":
		return tagInput
	case "image":
		return tagImage
	case "source":
		return tagSource
	case "video":
		return tagVideo
	case "audio":
		return tagAudio
	case "track":
		return tagTrack
	case "script":
		return tagScript
	case "link":
		return tagLink
	case "iframe":
		return tagIframe
	case "embed":
		return tagEmbed
	case "object":
		return tagObject
	default:
		return tagOther
	}
}

func hasNonHTMLSpace(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\n' && c != '\f' && c != '\r' {
			return true
		}
	}
	return false
}

func containsFoldASCIIBytes(haystack, lowerNeedle []byte) bool {
	n := len(lowerNeedle)
	if n == 0 || len(haystack) < n {
		return false
	}
	for i := 0; i <= len(haystack)-n; i++ {
		ok := true
		for j := 0; j < n; j++ {
			c := haystack[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != lowerNeedle[j] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

type attrRewrite struct {
	idx int
	val string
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
	var rewriteStack [4]attrRewrite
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
				sheet, did, err := in.cssBytes(page[start:])
				if err != nil {
					return visualPage{}, err
				}
				if did {
					page = append(page[:start], sheet...)
				}
			}
			// Any other white space, such as a no-break space, is text, with which a browser begins the body.
			if !fixed && hasNonHTMLSpace(page[start:]) {
				fixed = true
			}
			continue
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
		default:
			fixed, style = true, false
			continue
		}
		tagBytes, moreAttr := z.TagName()
		style = tt == xhtml.StartTagToken && string(tagBytes) == "style"
		if !fixed {
			if !headSeen && string(tagBytes) == "head" {
				headSeen, cspAt = true, len(page)
				continue
			}
			if !htmlSeen && !headSeen && string(tagBytes) == "html" {
				htmlSeen, cspAt = true, len(page)
				continue
			}
		}
		fixed = true
		if string(tagBytes) == "base" {
			page = page[:start]
			continue
		}
		if !moreAttr {
			continue
		}
		tk := classifyVisualTag(tagBytes)
		if tk == tagOther && !containsFoldASCIIBytes(page[start:], styleAttrBytes) {
			continue
		}
		rewrites := rewriteStack[:0]
		dropTag := false
		linkStylesheet := false
		var linkHrefs []string
		attrIdx := 0
		for moreAttr {
			var k, v []byte
			k, v, moreAttr = z.TagAttr()
			if tk == tagMeta && string(k) == "http-equiv" && bytes.EqualFold(bytes.TrimSpace(v), refreshBytes) {
				dropTag = true
				break
			}
			if string(k) == "style" {
				sheet, did, err := in.cssBytes(v)
				if err != nil {
					return visualPage{}, err
				}
				if did {
					rewrites = append(rewrites, attrRewrite{idx: attrIdx, val: string(sheet)})
				}
				attrIdx++
				continue
			}
			if tk != tagOther {
				if tk == tagLink {
					switch string(k) {
					case "rel":
						if containsFoldASCIIBytes(v, stylesheetBytes) {
							linkStylesheet = true
						}
					case "href":
						linkHrefs = append(linkHrefs, string(v))
					}
					attrIdx++
					continue
				}
				var (
					val string
					did bool
					err error
				)
				switch tk {
				case tagImg:
					switch string(k) {
					case "src":
						val, did, err = in.take(string(v), "image/")
					case "srcset":
						val, did, err = in.srcset(string(v))
					}
				case tagInput:
					if string(k) == "src" {
						val, did, err = in.take(string(v), "image/")
					}
				case tagImage:
					if string(k) == "href" || string(k) == "xlink:href" {
						val, did, err = in.take(string(v), "image/")
					}
				case tagSource:
					switch string(k) {
					case "src":
						val, did, err = in.take(string(v), "image/", "audio/", "video/")
					case "srcset":
						val, did, err = in.srcset(string(v))
					}
				case tagVideo:
					switch string(k) {
					case "src":
						val, did, err = in.take(string(v), "video/", "audio/")
					case "poster":
						val, did, err = in.take(string(v), "image/")
					}
				case tagAudio:
					if string(k) == "src" {
						val, did, err = in.take(string(v), "audio/", "video/")
					}
				case tagTrack:
					if string(k) == "src" {
						val, did, err = in.take(string(v), "text/vtt")
					}
				case tagScript:
					if string(k) == "src" {
						if _, local := localFilePath(string(v), in.cwd); local {
							err = fmt.Errorf("a visual takes in no %q: %s", string(v), visualParts["script src"])
						}
					}
				case tagIframe:
					if string(k) == "src" {
						if _, local := localFilePath(string(v), in.cwd); local {
							err = fmt.Errorf("a visual takes in no %q: %s", string(v), visualParts["iframe src"])
						}
					}
				case tagEmbed:
					if string(k) == "src" {
						if _, local := localFilePath(string(v), in.cwd); local {
							err = fmt.Errorf("a visual takes in no %q: %s", string(v), visualParts["embed src"])
						}
					}
				case tagObject:
					if string(k) == "data" {
						if _, local := localFilePath(string(v), in.cwd); local {
							err = fmt.Errorf("a visual takes in no %q: %s", string(v), visualParts["object data"])
						}
					}
				}
				if err != nil {
					return visualPage{}, err
				}
				if did {
					rewrites = append(rewrites, attrRewrite{idx: attrIdx, val: val})
				}
			}
			attrIdx++
		}
		if dropTag {
			page = page[:start]
			continue
		}
		if tk == tagLink && linkStylesheet {
			for _, href := range linkHrefs {
				if _, local := localFilePath(href, in.cwd); local {
					return visualPage{}, fmt.Errorf("a visual takes in no %q: %s", href, visualParts["link href"])
				}
			}
		}
		if len(rewrites) > 0 {
			tz := xhtml.NewTokenizer(bytes.NewReader(page[start:]))
			tz.Next()
			tok := tz.Token()
			for _, rw := range rewrites {
				if rw.idx < len(tok.Attr) {
					tok.Attr[rw.idx].Val = rw.val
				}
			}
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

// visualInliner turns references to workspace files into data: URIs.
type visualInliner struct {
	root, cwd string
	shut      []string
	count     int
	bytes     int
}

// visualParts say what to do instead for the files that a page cannot take in.
var visualParts = map[string]string{
	"script src": "put its code into a <script>", "link href": "put its rules into a <style>",
	"iframe src": "put its content into the page", "embed src": "put its content into the page", "object data": "put its content into the page",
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

// cssBytes rewrites the local pictures and fonts of a stylesheet or style attribute without allocating when nothing changes.
func (in *visualInliner) cssBytes(sheet []byte) ([]byte, bool, error) {
	if len(sheet) == 0 {
		return nil, false, nil
	}
	// A CSS sheet without url(, @import, or backslash escapes cannot reference any external or local resource.
	if !containsFoldASCIIBytes(sheet, urlParenBytes) && !containsFoldASCIIBytes(sheet, atImportBytes) && bytes.IndexByte(sheet, '\\') < 0 {
		return nil, false, nil
	}
	inp := parse.NewInputBytes(sheet)
	defer inp.Restore()
	lex := css.NewLexer(inp)
	var out []byte
	pos := 0
	changed, imports := false, false
	for {
		kind, data := lex.Next()
		if kind == css.ErrorToken {
			if err := lex.Err(); err != io.EOF {
				return nil, false, err
			}
			return out, changed, nil
		}
		tokStart := pos
		pos += len(data)
		switch kind {
		case css.AtKeywordToken:
			imports = bytes.EqualFold(data, atImportBytes)
		case css.SemicolonToken:
			imports = false
		case css.StringToken, css.URLToken:
			if kind == css.StringToken && !imports {
				break
			}
			raw := data
			if kind == css.URLToken && len(raw) >= len("url(") {
				raw = raw[len("url("):]
				raw = bytes.TrimSuffix(raw, []byte{')'})
				raw = bytes.TrimSpace(raw)
			}
			raw = bytes.Trim(raw, `"'`)
			src := string(raw)
			if _, local := localFilePath(src, in.cwd); !local {
				break
			}
			if imports {
				return nil, false, fmt.Errorf("a visual takes in no %q: %s", src, visualParts["link href"])
			}
			if strings.Contains(src, `\`) {
				return nil, false, fmt.Errorf("write the path %q without a backslash", src)
			}
			uri, _, err := in.take(src, "image/", "font/")
			if err != nil {
				return nil, false, err
			}
			if !changed {
				out = make([]byte, 0, len(sheet)+len(uri)+8)
				out = append(out, sheet[:tokStart]...)
				changed = true
			}
			out = append(out, `url("`...)
			out = append(out, uri...)
			out = append(out, `")`...)
			continue
		}
		if changed {
			out = append(out, data...)
		}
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
	const prefix = "data:"
	const mid = ";base64,"
	var sb strings.Builder
	sb.Grow(len(prefix) + len(mimeType) + len(mid) + base64.StdEncoding.EncodedLen(len(data)))
	sb.WriteString(prefix)
	sb.WriteString(mimeType)
	sb.WriteString(mid)
	// Encode in 3072-byte multiples (exact 4096-byte base64 blocks) on the stack to avoid
	// allocating a streaming base64.encoder on the heap.
	const rawChunk = 3 * 1024
	var b64Buf [4 * 1024]byte
	for off := 0; off < len(data); off += rawChunk {
		end := min(off+rawChunk, len(data))
		chunk := data[off:end]
		n := base64.StdEncoding.EncodedLen(len(chunk))
		base64.StdEncoding.Encode(b64Buf[:n], chunk)
		sb.Write(b64Buf[:n])
	}
	return sb.String(), true, nil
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
	if s == "" || s[0] == '#' || strings.HasPrefix(s, "//") {
		return "", false
	}
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "data:") {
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
