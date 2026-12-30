package office

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tdewolff/parse/v2"
	tparsexml "github.com/tdewolff/parse/v2/xml"
)

var (
	errMalformedXML = errors.New("malformed XML")
	errTooDeep      = errors.New("XML elements are nested too deeply")
)

// maxDepth is how deep elements may be nested, as in encoding/xml.
const maxDepth = 10_000

type xmlTokenKind uint8

const (
	xmlEOF xmlTokenKind = iota
	xmlStart
	xmlEnd
	xmlCharData
	xmlCData
)

// xmlAttrPair holds one raw key/value pair parsed by tdewolff/parse/v2/xml.
// Slices alias the lexer's private input buffer and remain valid for the lifetime of xmlScanner.
type xmlAttrPair struct {
	key []byte
	val []byte
}

// xmlScanner wraps github.com/tdewolff/parse/v2/xml.Lexer as a streaming pull scanner
// over UTF-8 XML bytes. The attrs slice returned by next() is reused across calls.
type xmlScanner struct {
	lex          *tparsexml.Lexer
	attrs        []xmlAttrPair
	attrsBuf     [8]xmlAttrPair
	pendingClose []byte
	depth        int
	err          error
}

func newXMLScanner(data []byte) xmlScanner {
	var sc xmlScanner
	sc.init(data, false)
	return sc
}

// init initializes s in place over data. When owned is true and cap(data) > len(data),
// parse.NewInputBytes writes its NUL sentinel in place without copying data.
func (s *xmlScanner) init(data []byte, owned bool) {
	// Skip optional UTF-8 BOM.
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	var in *parse.Input
	if owned && cap(data) > len(data) {
		in = parse.NewInputBytes(data)
	} else {
		// Cap the slice to len so parse.NewInputBytes appends its NUL sentinel into a private copy
		// instead of mutating caller-owned or concurrently shared zip bytes.
		in = parse.NewInputBytes(data[:len(data):len(data)])
	}
	s.lex = tparsexml.NewLexer(in)
	s.attrs = s.attrsBuf[:0]
	s.pendingClose = nil
	s.depth = 0
	s.err = nil
}

func xmlLocalName(raw []byte) []byte {
	if len(raw) >= 2 && raw[0] != ':' && raw[1] == ':' {
		return raw[2:]
	}
	if i := bytes.IndexByte(raw, ':'); i >= 0 {
		return raw[i+1:]
	}
	return raw
}

func (s *xmlScanner) fail() (xmlTokenKind, []byte, []xmlAttrPair, []byte) {
	s.err = errMalformedXML
	return xmlEOF, nil, nil, nil
}

func (s *xmlScanner) next() (kind xmlTokenKind, name []byte, attrs []xmlAttrPair, text []byte) {
	if s.pendingClose != nil {
		name = s.pendingClose
		s.pendingClose = nil
		return xmlEnd, name, nil, nil
	}
	if s.err != nil {
		return xmlEOF, nil, nil, nil
	}
	for {
		tt, raw := s.lex.Next()
		switch tt {
		case tparsexml.ErrorToken:
			// Text that ends inside an element has lost the rest.
			if err := s.lex.Err(); err != nil && err != io.EOF || s.depth > 0 {
				s.err = errMalformedXML
			}
			return xmlEOF, nil, nil, nil
		case tparsexml.TextToken:
			return xmlCharData, nil, nil, s.lex.Text()
		case tparsexml.CDATAToken:
			if !bytes.HasSuffix(raw, []byte("]]>")) {
				return s.fail()
			}
			return xmlCData, nil, nil, s.lex.Text()
		case tparsexml.CommentToken:
			if !bytes.HasSuffix(raw, []byte("-->")) {
				return s.fail()
			}
			continue
		case tparsexml.DOCTYPEToken:
			if len(raw) == 0 || raw[len(raw)-1] != '>' {
				return s.fail()
			}
			continue
		case tparsexml.StartTagPIToken:
			for {
				pt, _ := s.lex.Next()
				if pt == tparsexml.StartTagClosePIToken {
					break
				}
				if pt != tparsexml.AttributeToken {
					return s.fail()
				}
			}
			continue
		case tparsexml.EndTagToken:
			tname := s.lex.Text()
			if len(tname) == 0 || len(raw) == 0 || raw[len(raw)-1] != '>' {
				return s.fail()
			}
			s.depth--
			return xmlEnd, xmlLocalName(tname), nil, nil
		case tparsexml.StartTagToken:
			tname := s.lex.Text()
			if len(tname) == 0 {
				return s.fail()
			}
			local := xmlLocalName(tname)
			s.attrs = s.attrs[:0]
			for {
				at, _ := s.lex.Next()
				switch at {
				case tparsexml.AttributeToken:
					val := s.lex.AttrVal()
					if len(val) < 2 || (val[0] != '"' && val[0] != '\'') || val[len(val)-1] != val[0] {
						return s.fail()
					}
					s.attrs = append(s.attrs, xmlAttrPair{
						key: s.lex.Text(),
						val: val[1 : len(val)-1],
					})
				case tparsexml.StartTagCloseToken:
					if s.depth++; s.depth > maxDepth {
						s.err = errTooDeep
						return xmlEOF, nil, nil, nil
					}
					return xmlStart, local, s.attrs, nil
				case tparsexml.StartTagCloseVoidToken:
					s.pendingClose = local
					return xmlStart, local, s.attrs, nil
				default:
					return s.fail()
				}
			}
		default:
			return s.fail()
		}
	}
}

// checkDepth reports elements in data that are nested too deeply for a reader that calls itself.
func checkDepth(data []byte) error {
	sc := newXMLScanner(data)
	for {
		if kind, _, _, _ := sc.next(); kind == xmlEOF {
			if sc.err == errTooDeep {
				return errTooDeep
			}
			return nil
		}
	}
}

// skipElement advances past the matching closing tag of the start element just read.
func (s *xmlScanner) skipElement() bool {
	depth := 1
	for depth > 0 {
		kind, _, _, _ := s.next()
		switch kind {
		case xmlStart:
			depth++
		case xmlEnd:
			depth--
		case xmlEOF:
			if s.err == nil {
				s.err = errMalformedXML
			}
			return false
		}
	}
	return s.err == nil
}

// xmlAttrRaw finds the attribute with local name target in attrs.
// If requirePrefix is true, only attributes with a namespace prefix (e.g. r:id) match.
func xmlAttrRaw(attrs []xmlAttrPair, target string, requirePrefix bool) ([]byte, bool) {
	for _, a := range attrs {
		key := a.key
		if !requirePrefix && len(key) == len(target) && string(key) == target {
			return a.val, true
		}
		var colon int
		if len(key) >= 2 && key[0] != ':' && key[1] == ':' {
			colon = 1
		} else {
			colon = bytes.IndexByte(key, ':')
		}
		if requirePrefix && colon < 0 {
			continue
		}
		local := key
		if colon >= 0 {
			local = key[colon+1:]
		}
		if len(local) == len(target) && string(local) == target {
			return a.val, true
		}
	}
	return nil, false
}

func xmlAttr(attrs []xmlAttrPair, name string) string {
	val, ok := xmlAttrRaw(attrs, name, false)
	if !ok {
		return ""
	}
	return xmlUnescapeString(val)
}

func xmlAttrPrefixed(attrs []xmlAttrPair, name string) string {
	val, ok := xmlAttrRaw(attrs, name, true)
	if !ok {
		return ""
	}
	return xmlUnescapeString(val)
}

func xmlAttrInt(attrs []xmlAttrPair, name string) (int, bool) {
	val, ok := xmlAttrRaw(attrs, name, false)
	if !ok || len(val) == 0 {
		return 0, false
	}
	return parseBytesInt(val)
}

func parseBytesInt(b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, false
	}
	neg := false
	i := 0
	if b[0] == '-' {
		neg = true
		i = 1
	} else if b[0] == '+' {
		i = 1
	}
	if i >= len(b) {
		return 0, false
	}
	v := 0
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	if neg {
		v = -v
	}
	return v, true
}

func xmlUnescapeString(b []byte) string {
	if bytes.IndexByte(b, '&') < 0 {
		return string(b)
	}
	if len(b) <= 256 {
		var buf [256]byte
		return string(xmlAppendUnescaped(buf[:0], b))
	}
	var sb strings.Builder
	sb.Grow(len(b))
	xmlWriteUnescaped(&sb, b)
	return sb.String()
}

// scanCellAttrs extracts r, s, and t attributes of a worksheet <c> tag in a single pass.
func scanCellAttrs(attrs []xmlAttrPair) (refBytes, tBytes []byte, styleID int) {
	for _, a := range attrs {
		key := a.key
		if len(key) == 1 {
			switch key[0] {
			case 'r':
				refBytes = a.val
			case 's':
				styleID, _ = parseBytesInt(a.val)
			case 't':
				tBytes = a.val
			}
			continue
		}
		if colon := bytes.IndexByte(key, ':'); colon >= 0 {
			key = key[colon+1:]
			if len(key) == 1 {
				switch key[0] {
				case 'r':
					refBytes = a.val
				case 's':
					styleID, _ = parseBytesInt(a.val)
				case 't':
					tBytes = a.val
				}
			}
		}
	}
	return refBytes, tBytes, styleID
}

// scanRelAttrs extracts Id, Type, Target, and TargetMode of a <Relationship> tag in a single pass.
func scanRelAttrs(attrs []xmlAttrPair) (idBytes, typeBytes, targetBytes, modeBytes []byte) {
	for _, a := range attrs {
		key := a.key
		if colon := bytes.IndexByte(key, ':'); colon >= 0 {
			key = key[colon+1:]
		}
		switch string(key) {
		case "Id":
			idBytes = a.val
		case "Type":
			typeBytes = a.val
		case "Target":
			targetBytes = a.val
		case "TargetMode":
			modeBytes = a.val
		}
	}
	return idBytes, typeBytes, targetBytes, modeBytes
}

func xmlWriteUnescaped(sb *strings.Builder, b []byte) {
	if bytes.IndexByte(b, '&') < 0 {
		sb.Write(b)
		return
	}
	var stackBuf [256]byte
	if len(b) <= len(stackBuf) {
		sb.Write(xmlAppendUnescaped(stackBuf[:0], b))
		return
	}
	sb.Write(xmlAppendUnescaped(make([]byte, 0, len(b)), b))
}

func xmlAppendUnescaped(dst, b []byte) []byte {
	for len(b) > 0 {
		amp := bytes.IndexByte(b, '&')
		if amp < 0 {
			return append(dst, b...)
		}
		if amp > 0 {
			dst = append(dst, b[:amp]...)
		}
		semi := bytes.IndexByte(b[amp+1:], ';')
		if semi < 0 {
			return append(dst, b[amp:]...)
		}
		ent := b[amp+1 : amp+1+semi]
		switch string(ent) {
		case "amp":
			dst = append(dst, '&')
		case "lt":
			dst = append(dst, '<')
		case "gt":
			dst = append(dst, '>')
		case "quot":
			dst = append(dst, '"')
		case "apos":
			dst = append(dst, '\'')
		default:
			if len(ent) >= 2 && ent[0] == '#' {
				var r uint64
				var err error
				if ent[1] == 'x' || ent[1] == 'X' {
					r, err = strconv.ParseUint(string(ent[2:]), 16, 32)
				} else {
					r, err = strconv.ParseUint(string(ent[1:]), 10, 32)
				}
				if err == nil && utf8.ValidRune(rune(r)) {
					dst = utf8.AppendRune(dst, rune(r))
				} else {
					dst = append(dst, b[amp:amp+1+semi+1]...)
				}
			} else {
				dst = append(dst, b[amp:amp+1+semi+1]...)
			}
		}
		b = b[amp+1+semi+1:]
	}
	return dst
}

// unescapeCellText puts back, in place, the characters that Excel writes as _xHHHH_ in the text of a cell.
func unescapeCellText(b []byte) []byte {
	i := bytes.Index(b, []byte("_x"))
	if i < 0 {
		return b
	}
	out := b[:i]
	for i < len(b) {
		if i+7 <= len(b) && b[i] == '_' && b[i+1] == 'x' && b[i+6] == '_' {
			if r, err := strconv.ParseUint(string(b[i+2:i+6]), 16, 16); err == nil && utf8.ValidRune(rune(r)) {
				out = utf8.AppendRune(out, rune(r))
				i += 7
				continue
			}
		}
		out = append(out, b[i])
		i++
	}
	return out
}

// escapeCellText is text for the file of a workbook, where unescapeCellText and Excel would read _xHHHH_ in it as a character.
func escapeCellText(text string) string {
	var out strings.Builder
	from := 0
	for i := 0; i+7 <= len(text); i++ {
		if text[i] != '_' || text[i+1] != 'x' || text[i+6] != '_' {
			continue
		}
		if _, err := strconv.ParseUint(text[i+2:i+6], 16, 16); err == nil {
			out.WriteString(text[from:i])
			out.WriteString("_x005F")
			from = i
		}
	}
	return out.String() + text[from:]
}

func equalFoldASCII(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range len(s) {
		a, c := b[i], s[i]
		if a == c {
			continue
		}
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if a != c {
			return false
		}
	}
	return true
}

func hasEditsForPart(edits Edits, part string) bool {
	if len(edits) == 0 {
		return false
	}
	n := len(part)
	for k := range edits {
		if len(k) > n && k[n] == '#' && k[:n] == part {
			return true
		}
	}
	return false
}
