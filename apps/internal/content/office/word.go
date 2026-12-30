package office

import (
	"bytes"
	"cmp"
	"path"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

// wordStyle is what a paragraph style says that the viewer shows.
type wordStyle struct {
	id            string
	name, basedOn string
	numID, level  string
}

type listKey struct {
	numID string
	level int
}

type word struct {
	*prose
	links  map[string]link
	styles map[string]wordStyle
	// formats are the marker formats of a list's levels by (numID, level), starts their first numbers, and counts the numbers given so far.
	formats map[listKey]string
	starts  map[listKey]int
	numIDs  map[string]string
	counts  map[listKey]int
}

func (d *Document) loadWord(edits Edits) error {
	part, err := d.pkg.main()
	if err != nil {
		return err
	}
	w := &word{prose: &prose{doc: d, part: part, edits: edits, word: true}, links: d.pkg.links(part), counts: map[listKey]int{}}
	w.readStyles()
	w.readLists()
	if !hasEditsForPart(edits, part) {
		return w.scanDocument(part)
	}
	root, err := d.pkg.xml(part)
	if err != nil {
		return err
	}
	body := child(root, "body")
	if body == nil {
		return ErrNotDocument
	}
	d.Blocks = w.blocks(body)
	return nil
}

func (w *word) readStyles() {
	w.styles = map[string]wordStyle{}
	stylesPart := w.doc.pkg.linked(w.part, "styles")
	if stylesPart == "" {
		return
	}
	data, bp, err := w.doc.pkg.readPooled(stylesPart)
	if err != nil {
		return
	}
	defer releaseZipBuf(bp)
	var sc xmlScanner
	sc.init(data, bp != nil)
	depth := 0
	var inParaStyle bool
	var styleID string
	var st wordStyle
	inPPr, inNumPr := false, false
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF {
			break
		}
		switch kind {
		case xmlStart:
			depth++
			switch depth {
			case 2:
				if string(name) == "style" {
					if typ, ok := xmlAttrRaw(attrs, "type", false); ok && string(typ) == "paragraph" {
						inParaStyle = true
						styleID = xmlAttr(attrs, "styleId")
						st = wordStyle{id: styleID}
					}
				}
			case 3:
				if inParaStyle {
					switch string(name) {
					case "name":
						st.name = strings.ToLower(xmlAttr(attrs, "val"))
					case "basedOn":
						st.basedOn = xmlAttr(attrs, "val")
					case "pPr":
						inPPr = true
					}
				}
			case 4:
				if inPPr && string(name) == "numPr" {
					inNumPr = true
				}
			case 5:
				if inNumPr {
					switch string(name) {
					case "numId":
						st.numID = xmlAttr(attrs, "val")
					case "ilvl":
						st.level = xmlAttr(attrs, "val")
					}
				}
			}
		case xmlEnd:
			switch depth {
			case 2:
				if inParaStyle {
					w.styles[styleID] = st
					inParaStyle = false
				}
			case 3:
				inPPr = false
			case 4:
				inNumPr = false
			}
			depth--
		}
	}
}

func (w *word) readLists() {
	w.formats, w.starts = map[listKey]string{}, map[listKey]int{}
	numPart := w.doc.pkg.linked(w.part, "numbering")
	if numPart == "" {
		return
	}
	data, bp, err := w.doc.pkg.readPooled(numPart)
	if err != nil {
		return
	}
	defer releaseZipBuf(bp)
	type lvlFmt struct {
		lvl, start int
		fmt        string
	}
	type numRef struct {
		numID, abstractID string
		starts            [][2]int // the levels that start over at a number of this list's own
	}
	kinds := map[string][]lvlFmt{}
	var nums []numRef
	var sc xmlScanner
	sc.init(data, bp != nil)
	depth := 0
	var curAbsID, curNumID, curNumAbs string
	var curLvls []lvlFmt
	var curStarts [][2]int
	curLvl, curStart := -1, 1
	inAbs, inNum := false, false
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF {
			break
		}
		switch kind {
		case xmlStart:
			depth++
			switch depth {
			case 2:
				switch string(name) {
				case "abstractNum":
					inAbs = true
					curAbsID = xmlAttr(attrs, "abstractNumId")
					curLvls = nil
				case "num":
					inNum = true
					curNumID = xmlAttr(attrs, "numId")
					curNumAbs = ""
					curStarts = nil
				}
			case 3:
				if inAbs && string(name) == "lvl" {
					lvl, _ := xmlAttrInt(attrs, "ilvl")
					curLvl, curStart = lvl, 1
				} else if inNum && string(name) == "lvlOverride" {
					curLvl, _ = xmlAttrInt(attrs, "ilvl")
				} else if inNum && string(name) == "abstractNumId" {
					curNumAbs = xmlAttr(attrs, "val")
				}
			case 4:
				switch {
				case curLvl < 0:
				case inAbs && string(name) == "start":
					curStart, _ = xmlAttrInt(attrs, "val")
				case inAbs && string(name) == "numFmt":
					curLvls = append(curLvls, lvlFmt{lvl: curLvl, start: curStart, fmt: xmlAttr(attrs, "val")})
				case inNum && string(name) == "startOverride":
					n, _ := xmlAttrInt(attrs, "val")
					curStarts = append(curStarts, [2]int{curLvl, n})
				}
			}
		case xmlEnd:
			switch depth {
			case 2:
				if inAbs {
					kinds[curAbsID] = curLvls
					inAbs = false
				} else if inNum {
					if curNumAbs != "" {
						nums = append(nums, numRef{numID: curNumID, abstractID: curNumAbs, starts: curStarts})
					}
					inNum = false
				}
			case 3:
				curLvl = -1
			}
			depth--
		}
	}
	w.numIDs = make(map[string]string, len(nums))
	for _, nr := range nums {
		w.numIDs[nr.numID] = nr.numID
		for _, lf := range kinds[nr.abstractID] {
			w.formats[listKey{nr.numID, lf.lvl}] = lf.fmt
			w.starts[listKey{nr.numID, lf.lvl}] = lf.start
		}
		for _, st := range nr.starts {
			w.starts[listKey{nr.numID, st[0]}] = st[1]
		}
	}
}

// blocks reads the content of a body or a table cell.
func (w *word) blocks(parent *etree.Element) []Block {
	out := make([]Block, 0, len(parent.Child))
	for _, tok := range parent.Child {
		e, ok := tok.(*etree.Element)
		if !ok {
			continue
		}
		switch e.Tag {
		case "p":
			p := w.paragraph(e)
			w.describe(p, child(e, "pPr"))
			media := w.media(e)
			// A paragraph that only holds a picture has no text to show.
			if len(media) == 0 || len(p.Runs) > 0 {
				out = append(out, Block{Paragraph: p})
			}
			out = append(out, media...)
		case "tbl":
			out = append(out, Block{Table: w.table(e)})
		case "sdt", "sdtContent", "customXml", "ins", "moveTo":
			out = append(out, w.blocks(e)...)
		}
	}
	return out
}

// describe fills in what the paragraph properties pr and the style they name say of p.
func (w *word) describe(p *Paragraph, pr *etree.Element) {
	var align, numID, level, id string
	if pr != nil {
		for _, tok := range pr.Child {
			c, ok := tok.(*etree.Element)
			if !ok {
				continue
			}
			switch c.Tag {
			case "jc":
				align = attr(c, "val")
			case "numPr":
				for _, ntok := range c.Child {
					nc, ok := ntok.(*etree.Element)
					if !ok {
						continue
					}
					switch nc.Tag {
					case "numId":
						numID = attr(nc, "val")
					case "ilvl":
						level = attr(nc, "val")
					}
				}
			case "pStyle":
				id = attr(c, "val")
			}
		}
	}
	w.describeValues(p, align, numID, level, id)
}

func (w *word) describeValues(p *Paragraph, align, numID, level, id string) {
	lvl := 0
	hasLvl := false
	if level != "" {
		lvl, _ = strconv.Atoi(level)
		hasLvl = true
	}
	w.describeFast(p, align, numID, lvl, hasLvl, id)
}

func (w *word) describeFast(p *Paragraph, align, numID string, lvl int, hasLvl bool, id string) {
	switch align {
	case "center":
		p.Align = "center"
	case "right", "end":
		p.Align = "right"
	}
	// A style may be based on another, and a damaged file may do so in a circle.
	for range 16 {
		if id == "" {
			break
		}
		s, ok := w.styles[id]
		if !ok {
			break
		}
		if p.Heading == 0 {
			if s.name == "title" {
				p.Heading = 1
			} else if rest, ok := strings.CutPrefix(s.name, "heading "); ok {
				if n, err := strconv.Atoi(rest); err == nil {
					p.Heading = min(max(n, 1), 6)
				}
			}
		}
		if numID == "" && s.numID != "" {
			numID = s.numID
			if !hasLvl && s.level != "" {
				lvl, _ = strconv.Atoi(s.level)
				hasLvl = true
			}
		}
		id = s.basedOn
	}
	if numID == "" || numID == "0" {
		return
	}
	key := listKey{numID, lvl}
	format, listed := w.formats[key]
	if !listed || format == "none" {
		return
	}
	p.Level = min(max(lvl, 0), 8)
	for deeper := p.Level + 1; deeper <= 8; deeper++ {
		delete(w.counts, listKey{numID, deeper})
	}
	if format == "bullet" {
		p.Marker = "•"
		return
	}
	if n, counting := w.counts[key]; counting {
		w.counts[key] = n + 1
	} else {
		w.counts[key] = listStart(w.starts[key])
	}
	p.Marker = number(w.counts[key], format) + "."
}

var romanNumerals = [...]struct {
	value int
	text  string
}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}}

// listStart keeps the number a file starts a list at within what Office allows, so a damaged file cannot ask for a marker of any length.
func listStart(n int) int { return min(max(n, 0), 32767) }

// number writes n in a list's number format; formats without a case here, and numbers below one, show as decimals.
func number(n int, format string) string {
	if n < 1 {
		return strconv.Itoa(n)
	}
	switch format {
	case "lowerLetter", "upperLetter":
		letters := strings.Repeat(string(rune('a'+(n-1)%26)), (n-1)/26+1)
		if format == "upperLetter" {
			return strings.ToUpper(letters)
		}
		return letters
	case "lowerRoman", "upperRoman":
		var b strings.Builder
		for _, r := range romanNumerals {
			for ; n >= r.value; n -= r.value {
				b.WriteString(r.text)
			}
		}
		if format == "upperRoman" {
			return strings.ToUpper(b.String())
		}
		return b.String()
	}
	return strconv.Itoa(n)
}

func (w *word) table(tbl *etree.Element) *Table {
	t := &Table{}
	for _, tr := range find(tbl, "tr", "tc") {
		var row []TableCell
		for _, tc := range find(tr, "tc", "tc") {
			span, _ := strconv.Atoi(attr(child(tc, "tcPr", "gridSpan"), "val"))
			row = append(row, TableCell{Span: min(max(span, 1), 64), Blocks: w.blocks(tc)})
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// media returns the pictures of paragraph p, and names what else is drawn in it.
func (w *word) media(p *etree.Element) []Block {
	var out []Block
	for _, d := range find(p, "drawing", "txbxContent") {
		blips := find(d, "blip", "txbxContent")
		if len(blips) == 0 {
			if len(find(d, "chart", "txbxContent")) > 0 {
				out = append(out, Block{Other: "chart"})
			}
			continue
		}
		var width, height float64
		if extent := find(d, "extent"); len(extent) > 0 {
			width, height = size(extent[0], "cx", "cy")
		}
		for _, b := range blips {
			if l, ok := w.links[relAttr(b, "embed")]; ok {
				out = append(out, picture(l.target, width, height))
			}
		}
	}
	return out
}

// picture returns the block of the picture in part, or names it when it is in a format the app cannot draw.
func picture(part string, width, height float64) Block {
	switch strings.ToLower(path.Ext(part)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp":
		return Block{Picture: &Picture{Part: part, Width: width, Height: height}}
	}
	return Block{Other: "picture"}
}

// Streaming read-only Word parser (bypasses etree DOM construction when document.xml has no edits).

func (w *word) scanDocument(part string) error {
	data, bp, err := w.doc.pkg.readPooled(part)
	if err != nil {
		return err
	}
	defer releaseZipBuf(bp)
	sh := w.pool()
	sh.useArena = true
	textCap := 0
	if est := len(data) / 6; est > 1024 {
		textCap = est
	}
	keyCap, keyPatchCap, textPatchCap := 0, 0, 0
	if estP := len(data) / 220; estP > 64 {
		sh.paraSlab = make([]Paragraph, estP)
		sh.runSlab = make([]Run, estP+estP/2)
		keyCap = estP * (len(part) + 4)
		keyPatchCap = estP
		textPatchCap = estP + estP/2
	}
	sh.acquireScratch(keyCap, textCap, keyPatchCap, textPatchCap)
	defer sh.releaseScratch()
	var sc xmlScanner
	sc.init(data, bp != nil)
	// Find root element.
	sawRoot := false
	sawBody := false
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF {
			if sc.err != nil {
				return sc.err
			}
			if !sawRoot {
				return ErrNotDocument
			}
			break
		}
		if kind == xmlStart {
			sawRoot = true
			// Scan children of root looking for <body>.
			for {
				ck, cname, _, _ := sc.next()
				if ck == xmlEOF {
					return cmp.Or(sc.err, errMalformedXML)
				}
				if ck == xmlEnd {
					break
				}
				if ck == xmlStart {
					if string(cname) == "body" && !sawBody {
						sawBody = true
						w.doc.Blocks = w.scanWordBlocksCap(&sc, max(16, len(data)/256))
					} else {
						sc.skipElement()
					}
				}
			}
			_ = name
			break
		}
	}
	if sc.err != nil {
		return sc.err
	}
	if !sawBody {
		return ErrNotDocument
	}
	sh.finalizeArena()
	return nil
}

func (w *word) scanWordBlocks(sc *xmlScanner) []Block {
	return w.scanWordBlocksCap(sc, 0)
}

func (w *word) scanWordBlocksCap(sc *xmlScanner, capHint int) []Block {
	var out []Block
	if capHint > 0 {
		out = make([]Block, 0, capHint)
	}
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return out
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "p":
			w.scanWordParagraph(sc, &out)
		case "tbl":
			out = append(out, Block{Table: w.scanWordTable(sc)})
		case "sdt", "sdtContent", "customXml", "ins", "moveTo":
			out = append(out, w.scanWordBlocks(sc)...)
		default:
			sc.skipElement()
		}
	}
}

func wordFlagOnRaw(attrs []xmlAttrPair) bool {
	val, ok := xmlAttrRaw(attrs, "val", false)
	if !ok {
		return true
	}
	switch string(val) {
	case "0", "false", "off", "none":
		return false
	}
	return true
}

func (w *word) scanWordParagraph(sc *xmlScanner, out *[]Block) {
	p := w.allocParagraphNextKey()
	acc := w.newRunAcc()
	var align, numID, styleID string
	var lvl int
	var hasLvl bool
	var media []Block
	w.scanWordParaChildren(sc, &acc, &align, &numID, &lvl, &hasLvl, &styleID, &media, true)
	p.Runs = acc.finish()
	w.describeFast(p, align, numID, lvl, hasLvl, styleID)
	if len(media) == 0 || len(p.Runs) > 0 {
		*out = append(*out, Block{Paragraph: p})
	}
	if len(media) > 0 {
		*out = append(*out, media...)
	}
}

func (w *word) scanWordParaChildren(sc *xmlScanner, acc *runAcc, align, numID *string, lvl *int, hasLvl *bool, styleID *string, media *[]Block, topLevel bool) {
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "pPr":
			if topLevel {
				w.scanWordPPr(sc, align, numID, lvl, hasLvl, styleID)
			} else {
				sc.skipElement()
			}
		case "r":
			w.scanWordRun(sc, acc, media)
		case "drawing":
			w.scanWordDrawing(sc, media)
		case "hyperlink", "ins", "moveTo", "smartTag", "sdt", "sdtContent", "fldSimple", "customXml", "dir", "bdo":
			w.scanWordParaChildren(sc, acc, align, numID, lvl, hasLvl, styleID, media, false)
		case "Fallback", "txbxContent":
			sc.skipElement()
		default:
			// Other elements (e.g. del, moveFrom, AlternateContent): skip runs, but scan for drawings outside Fallback/txbxContent.
			w.scanWordNonRunMedia(sc, media)
		}
	}
}

func (w *word) scanWordNonRunMedia(sc *xmlScanner, media *[]Block) {
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "drawing":
			w.scanWordDrawing(sc, media)
		case "Fallback", "txbxContent":
			sc.skipElement()
		default:
			w.scanWordNonRunMedia(sc, media)
		}
	}
}

func (w *word) scanWordPPr(sc *xmlScanner, align, numID *string, lvl *int, hasLvl *bool, styleID *string) {
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "jc":
			if raw, ok := xmlAttrRaw(attrs, "val", false); ok {
				switch string(raw) {
				case "center":
					*align = "center"
				case "right":
					*align = "right"
				case "end":
					*align = "end"
				}
			}
			sc.skipElement()
		case "pStyle":
			if raw, ok := xmlAttrRaw(attrs, "val", false); ok && len(raw) > 0 {
				if st, exists := w.styles[string(raw)]; exists {
					*styleID = st.id
				} else if bytes.IndexByte(raw, '&') >= 0 {
					*styleID = xmlUnescapeString(raw)
				}
			}
			sc.skipElement()
		case "numPr":
			for {
				nk, nname, nattrs, _ := sc.next()
				if nk == xmlEOF || nk == xmlEnd {
					break
				}
				if nk != xmlStart {
					continue
				}
				switch string(nname) {
				case "numId":
					if raw, ok := xmlAttrRaw(nattrs, "val", false); ok && len(raw) > 0 {
						if interned, found := w.numIDs[string(raw)]; found {
							*numID = interned
						} else if string(raw) == "0" {
							*numID = "0"
						} else if bytes.IndexByte(raw, '&') >= 0 {
							*numID = xmlUnescapeString(raw)
						}
					}
				case "ilvl":
					if v, ok := xmlAttrInt(nattrs, "val"); ok {
						*lvl = v
						*hasLvl = true
					}
				}
				sc.skipElement()
			}
		default:
			sc.skipElement()
		}
	}
}

type rawPiece struct {
	data    []byte
	isCData bool
}

type runRawQueue struct {
	single   rawPiece
	extra    []rawPiece
	hasParts bool
}

func (q *runRawQueue) add(acc *runAcc, look Run, sawRPr bool, raw []byte, isCData bool) {
	if len(raw) == 0 {
		return
	}
	if sawRPr {
		acc.addRaw(look, raw, isCData)
		return
	}
	if !q.hasParts {
		q.single = rawPiece{data: raw, isCData: isCData}
		q.hasParts = true
		return
	}
	if q.extra == nil {
		q.extra = make([]rawPiece, 0, 4)
		q.extra = append(q.extra, q.single)
	}
	q.extra = append(q.extra, rawPiece{data: raw, isCData: isCData})
}

func (q *runRawQueue) flush(acc *runAcc, look Run) {
	if !q.hasParts {
		return
	}
	if q.extra != nil {
		for _, tp := range q.extra {
			acc.addRaw(look, tp.data, tp.isCData)
		}
		q.extra = nil
	} else {
		acc.addRaw(look, q.single.data, q.single.isCData)
	}
	q.single = rawPiece{}
	q.hasParts = false
}

var (
	tabBytes = []byte{'\t'}
	nlBytes  = []byte{'\n'}
)

func (w *word) scanWordRun(sc *xmlScanner, acc *runAcc, media *[]Block) {
	var look Run
	var q runRawQueue
	sawRPr := false
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			break
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "rPr":
			sawRPr = true
			for {
				rk, rname, rattrs, _ := sc.next()
				if rk == xmlEOF || rk == xmlEnd {
					break
				}
				if rk != xmlStart {
					continue
				}
				switch string(rname) {
				case "b":
					look.Bold = wordFlagOnRaw(rattrs)
				case "i":
					look.Italic = wordFlagOnRaw(rattrs)
				case "u":
					look.Underline = wordFlagOnRaw(rattrs)
				case "strike":
					look.Strike = wordFlagOnRaw(rattrs)
				case "color":
					if raw, ok := xmlAttrRaw(rattrs, "val", false); ok {
						look.Color = acc.sh.internRGB(raw)
					}
				}
				sc.skipElement()
			}
			q.flush(acc, look)
		case "t":
			raw, isCData := w.scanElementTextRaw(sc)
			q.add(acc, look, sawRPr, raw, isCData)
		case "tab":
			q.add(acc, look, sawRPr, tabBytes, true)
			sc.skipElement()
		case "cr":
			q.add(acc, look, sawRPr, nlBytes, true)
			sc.skipElement()
		case "br":
			typ, _ := xmlAttrRaw(attrs, "type", false)
			if len(typ) == 0 || string(typ) == "textWrapping" {
				q.add(acc, look, sawRPr, nlBytes, true)
			}
			sc.skipElement()
		case "drawing":
			w.scanWordDrawing(sc, media)
		case "Fallback", "txbxContent":
			sc.skipElement()
		default:
			w.scanWordNonRunMedia(sc, media)
		}
	}
	q.flush(acc, look)
}

func (w *prose) scanElementTextRaw(sc *xmlScanner) (data []byte, isCData bool) {
	sh := w.pool()
	var first []byte
	var firstIsCData bool
	multi := false
	sh.rawScratch = sh.rawScratch[:0]
	depth := 1
	for depth > 0 {
		kind, _, _, text := sc.next()
		switch kind {
		case xmlEOF:
			depth = 0
		case xmlStart:
			depth++
		case xmlEnd:
			depth--
		case xmlCharData, xmlCData:
			if depth != 1 || len(text) == 0 {
				continue
			}
			if first == nil && !multi {
				first = text
				firstIsCData = kind == xmlCData
			} else {
				if !multi {
					multi = true
					if firstIsCData {
						sh.rawScratch = append(sh.rawScratch, first...)
					} else {
						sh.rawScratch = xmlAppendUnescaped(sh.rawScratch, first)
					}
					first = nil
				}
				if kind == xmlCData {
					sh.rawScratch = append(sh.rawScratch, text...)
				} else {
					sh.rawScratch = xmlAppendUnescaped(sh.rawScratch, text)
				}
			}
		}
	}
	if multi {
		return sh.rawScratch, true
	}
	return first, firstIsCData
}

func (w *word) scanWordDrawing(sc *xmlScanner, media *[]Block) {
	var blips []string
	var width, height float64
	hasExtent := false
	hasChart := false
	depth := 1
	for depth > 0 {
		kind, name, attrs, _ := sc.next()
		switch kind {
		case xmlEOF:
			depth = 0
		case xmlStart:
			switch string(name) {
			case "Fallback", "txbxContent":
				sc.skipElement()
				continue
			case "extent":
				if !hasExtent {
					hasExtent = true
					width, height = sizeAttrs(attrs, "cx", "cy")
				}
			case "blip":
				if embed := xmlAttrPrefixed(attrs, "embed"); embed != "" {
					blips = append(blips, embed)
				}
			case "chart":
				hasChart = true
			}
			depth++
		case xmlEnd:
			depth--
		}
	}
	if len(blips) == 0 {
		if hasChart {
			*media = append(*media, Block{Other: "chart"})
		}
		return
	}
	for _, embed := range blips {
		if l, ok := w.links[embed]; ok {
			*media = append(*media, picture(l.target, width, height))
		}
	}
}

func sizeAttrs(attrs []xmlAttrPair, wAttr, hAttr string) (float64, float64) {
	var w, h float64
	if raw, ok := xmlAttrRaw(attrs, wAttr, false); ok {
		w, _ = strconv.ParseFloat(string(raw), 64)
	}
	if raw, ok := xmlAttrRaw(attrs, hAttr, false); ok {
		h, _ = strconv.ParseFloat(string(raw), 64)
	}
	return w / emuPerPoint, h / emuPerPoint
}

func (w *word) scanWordTable(sc *xmlScanner) *Table {
	sh := w.pool()
	t := sh.allocTable()
	var rowBuf [8][]TableCell
	rows := rowBuf[:0]
	w.scanWordTableRows(sc, &rows)
	t.Rows = sh.copyTableRows(rows)
	return t
}

func (w *word) scanWordTableRows(sc *xmlScanner, rows *[][]TableCell) {
	sh := w.pool()
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "tr":
			var cellBuf [8]TableCell
			row := cellBuf[:0]
			w.scanWordTableCells(sc, &row)
			*rows = append(*rows, sh.copyCells(row))
		case "Fallback", "tc":
			sc.skipElement()
		default:
			w.scanWordTableRows(sc, rows)
		}
	}
}

func (w *word) scanWordTableCells(sc *xmlScanner, row *[]TableCell) {
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "tc":
			*row = append(*row, w.scanWordTableCell(sc))
		case "Fallback":
			sc.skipElement()
		default:
			w.scanWordTableCells(sc, row)
		}
	}
}

func (w *word) scanWordTableCell(sc *xmlScanner) TableCell {
	span := 1
	var blkBuf [4]Block
	blocks := blkBuf[:0]
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return TableCell{Span: span, Blocks: w.pool().copyBlocks(blocks)}
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "tcPr":
			for {
				pk, pname, pattrs, _ := sc.next()
				if pk == xmlEOF || pk == xmlEnd {
					break
				}
				if pk != xmlStart {
					continue
				}
				if string(pname) == "gridSpan" {
					if v, ok := xmlAttrInt(pattrs, "val"); ok {
						span = min(max(v, 1), 64)
					}
				}
				sc.skipElement()
			}
		case "p":
			w.scanWordParagraph(sc, &blocks)
		case "tbl":
			blocks = append(blocks, Block{Table: w.scanWordTable(sc)})
		case "sdt", "sdtContent", "customXml", "ins", "moveTo":
			blocks = append(blocks, w.scanWordBlocks(sc)...)
		default:
			sc.skipElement()
		}
	}
}
