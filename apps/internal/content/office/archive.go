package office

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"hash/crc32"
	"io"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/beevik/etree"
)

const maxPooledZipBuf = 4 << 20

var zipBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 32<<10)
		return &b
	},
}

type pooledFlate struct {
	br bytes.Reader
	fr io.ReadCloser
}

var flateReaderPool = sync.Pool{
	New: func() any {
		pf := &pooledFlate{}
		pf.fr = flate.NewReader(&pf.br)
		return pf
	},
}

func releaseZipBuf(bp *[]byte) {
	if bp == nil {
		return
	}
	*bp = (*bp)[:0]
	zipBufPool.Put(bp)
}

// archive is the zip package of a document. Parts are parsed when asked for, and only those marked changed are written anew: every other entry is copied as it is.
type archive struct {
	rawData []byte
	zip     *zip.Reader
	files   map[string]*zip.File
	parsed  map[string]*etree.Document
	rels    map[string]map[string]link
	changed map[string]bool
	// moved are the new names of parts that bytes writes under another one.
	moved map[string]string
}

func openArchive(data []byte) (*archive, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	a := &archive{
		rawData: data,
		zip:     zr,
		files:   make(map[string]*zip.File, len(zr.File)),
		rels:    map[string]map[string]link{},
		changed: map[string]bool{},
	}
	total := uint64(0)
	for _, f := range zr.File {
		// The reader fails an entry that unpacks to more than its header says.
		if total += f.UncompressedSize64; f.UncompressedSize64 > maxUnpacked || total > maxUnpacked {
			return nil, ErrTooLarge
		}
		a.files[f.Name] = f
	}
	return a, nil
}

func (a *archive) read(name string) ([]byte, error) {
	f := a.files[name]
	if f == nil {
		return nil, fmt.Errorf("the document has no part %s", name)
	}
	return readFile(f)
}

// readFile unpacks f to its end, where the reader checks the length and the checksum: saving what a damaged entry still holds would make the damage look sound.
func readFile(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var out bytes.Buffer
	// The buffer asks for bytes.MinRead free ones to find the end.
	out.Grow(int(min(f.UncompressedSize64, maxUnpacked)) + bytes.MinRead)
	if _, err := out.ReadFrom(io.LimitReader(r, maxUnpacked+1)); err != nil {
		return nil, err
	}
	if out.Len() > maxUnpacked {
		return nil, ErrTooLarge
	}
	return out.Bytes(), nil
}

// verify reads every part to its end and reports the first damaged one, for a reader that takes what it gets of it.
func (a *archive) verify() error {
	for _, f := range a.zip.File {
		_, bp, err := a.readFilePooled(f)
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		releaseZipBuf(bp)
	}
	return nil
}

// readPooled reads a zip part into a pooled buffer for transient streaming scans.
// Callers must invoke releaseZipBuf(bp) when finished and must not retain slices aliasing the returned buffer.
func (a *archive) readPooled(name string) (data []byte, bp *[]byte, err error) {
	f := a.files[name]
	if f == nil {
		return nil, nil, fmt.Errorf("the document has no part %s", name)
	}
	return a.readFilePooled(f)
}

func (a *archive) readFilePooled(f *zip.File) (data []byte, bp *[]byte, err error) {
	sz := f.UncompressedSize64
	if sz == 0 || sz > maxPooledZipBuf {
		b, err := readFile(f)
		return b, nil, err
	}
	if len(a.rawData) > 0 {
		switch f.Method {
		case zip.Store:
			if off, offErr := f.DataOffset(); offErr == nil && off >= 0 && uint64(off)+sz <= uint64(len(a.rawData)) {
				slice := a.rawData[off : off+int64(sz)]
				if f.CRC32 != 0 && crc32.ChecksumIEEE(slice) != f.CRC32 {
					return nil, nil, zip.ErrChecksum
				}
				return slice, nil, nil
			}
		case zip.Deflate:
			if f.CompressedSize64 > 0 {
				if off, offErr := f.DataOffset(); offErr == nil && off >= 0 && uint64(off)+f.CompressedSize64 <= uint64(len(a.rawData)) {
					raw := a.rawData[off : off+int64(f.CompressedSize64)]
					pf := flateReaderPool.Get().(*pooledFlate)
					pf.br.Reset(raw)
					_ = pf.fr.(flate.Resetter).Reset(&pf.br, nil)
					bp = zipBufPool.Get().(*[]byte)
					buf := *bp
					want := int(sz)
					// Reserve 1 extra byte past want so parse.NewInputBytes appends its NUL sentinel in place without reallocating.
					if cap(buf) < want+1 {
						buf = make([]byte, want, want+1)
					} else {
						buf = buf[:want]
					}
					n, rerr := io.ReadFull(pf.fr, buf)
					var extra [1]byte
					extraN := 0
					if rerr == nil {
						var eofErr error
						extraN, eofErr = pf.fr.Read(extra[:])
						if eofErr != nil && eofErr != io.EOF {
							rerr = eofErr
						}
					}
					pf.br.Reset(nil)
					flateReaderPool.Put(pf)
					if extraN == 0 && (rerr == nil || rerr == io.EOF || rerr == io.ErrUnexpectedEOF) {
						if f.CRC32 != 0 && crc32.ChecksumIEEE(buf[:n]) != f.CRC32 {
							*bp = buf[:0]
							zipBufPool.Put(bp)
							return nil, nil, zip.ErrChecksum
						}
						*bp = buf[:n]
						return buf[:n], bp, nil
					}
					*bp = buf[:0]
					zipBufPool.Put(bp)
				}
			}
		}
	}
	b, err := readFile(f)
	return b, nil, err
}

// xml returns the root element of a part.
func (a *archive) xml(name string) (*etree.Element, error) {
	doc := a.parsed[name]
	if doc == nil {
		data, err := a.read(name)
		if err != nil {
			return nil, err
		}
		if err := checkDepth(data); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		doc = etree.NewDocument()
		doc.ReadSettings.PreserveCData = true
		// A line break in an attribute, as in the description of a picture, is one only as a character reference: written as it is, it reads as a space.
		doc.WriteSettings.CanonicalAttrVal = true
		if err := doc.ReadFromBytes(data); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if a.parsed == nil {
			a.parsed = map[string]*etree.Document{}
		}
		a.parsed[name] = doc
	}
	if doc.Root() == nil {
		return nil, fmt.Errorf("%s is empty", name)
	}
	return doc.Root(), nil
}

func (a *archive) bytes() ([]byte, error) {
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range a.zip.File {
		if to := a.moved[f.Name]; to != "" {
			if err := copyAs(zw, f, to); err != nil {
				return nil, err
			}
			continue
		}
		if !a.changed[f.Name] {
			if err := zw.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified})
		if err != nil {
			return nil, err
		}
		if _, err := a.parsed[f.Name].WriteTo(w); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// copyAs writes f into zw as it is, under another name.
func copyAs(zw *zip.Writer, f *zip.File, name string) error {
	r, err := f.OpenRaw()
	if err != nil {
		return err
	}
	head := f.FileHeader
	head.Name = name
	w, err := zw.CreateRaw(&head)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

// link is a relationship of one part to another.
type link struct{ kind, target string }

type relEntry struct {
	id, kind, target string
}

func (a *archive) relsFile(part string) *zip.File {
	if part == "" {
		return a.files["_rels/.rels"]
	}
	if len(part) < 160 && part[0] != '/' && part[len(part)-1] != '/' && !strings.Contains(part, "//") {
		var buf [192]byte
		slash := strings.LastIndexByte(part, '/')
		var b []byte
		if slash < 0 {
			b = append(buf[:0], "_rels/"...)
			b = append(b, part...)
			b = append(b, ".rels"...)
		} else {
			b = append(buf[:0], part[:slash]...)
			b = append(b, "/_rels/"...)
			b = append(b, part[slash+1:]...)
			b = append(b, ".rels"...)
		}
		return a.files[string(b)]
	}
	relPart := path.Join(path.Dir(part), "_rels", path.Base("/"+part)+".rels")
	return a.files[relPart]
}

func resolveRelTarget(baseDir string, targetB []byte) string {
	if bytes.IndexByte(targetB, '&') >= 0 {
		target := xmlUnescapeString(targetB)
		if strings.HasPrefix(target, "/") {
			return strings.TrimPrefix(path.Clean(target), "/")
		}
		return path.Join(baseDir, target)
	}
	if len(targetB) > 0 && targetB[0] == '/' {
		return strings.TrimPrefix(path.Clean(string(targetB)), "/")
	}
	// Fast path for simple relative paths like "../notesSlides/notesSlide1.xml" or "slides/slide1.xml".
	dir := baseDir
	rem := targetB
	for bytes.HasPrefix(rem, []byte("../")) {
		rem = rem[3:]
		if slash := strings.LastIndexByte(dir, '/'); slash >= 0 {
			dir = dir[:slash]
		} else {
			dir = ""
		}
	}
	if !bytes.Contains(rem, []byte("..")) && !bytes.Contains(rem, []byte("//")) && !bytes.HasPrefix(rem, []byte("./")) && !bytes.Contains(rem, []byte("/./")) && (len(rem) == 0 || rem[len(rem)-1] != '/') {
		if dir == "" || dir == "." {
			return string(rem)
		}
		if len(dir)+1+len(rem) <= 256 {
			var buf [256]byte
			b := append(buf[:0], dir...)
			b = append(b, '/')
			b = append(b, rem...)
			return string(b)
		}
		return dir + "/" + string(rem)
	}
	return path.Join(baseDir, string(targetB))
}

func relKindBase(typB []byte) string {
	if bytes.IndexByte(typB, '&') >= 0 {
		return path.Base(xmlUnescapeString(typB))
	}
	// Strip trailing slashes if any, then slice after last '/'.
	end := len(typB)
	for end > 1 && typB[end-1] == '/' {
		end--
	}
	b := typB[:end]
	if slash := bytes.LastIndexByte(b, '/'); slash >= 0 {
		b = b[slash+1:]
	}
	switch string(b) {
	case "notesSlide":
		return "notesSlide"
	case "slide":
		return "slide"
	case "image":
		return "image"
	case "worksheet":
		return "worksheet"
	case "styles":
		return "styles"
	case "officeDocument":
		return "officeDocument"
	case "numbering":
		return "numbering"
	case "sharedStrings":
		return "sharedStrings"
	}
	return string(b)
}

func baseDirOf(part string) string {
	if part == "" {
		return "."
	}
	if part[0] != '/' && part[len(part)-1] != '/' && !strings.Contains(part, "//") {
		if slash := strings.LastIndexByte(part, '/'); slash >= 0 {
			return part[:slash]
		}
		return "."
	}
	return path.Dir(part)
}

// readLinksSlice parses the relationships of part into a compact slice without mutating a.rels (safe for concurrent readers). It is not ok when the file that holds them is damaged, as opposed to a part that has none.
func (a *archive) readLinksSlice(part string) (out []relEntry, ok bool) {
	return a.readLinksSliceInto(nil, part)
}

// readLinksSliceInto appends the relationships of part into dst without mutating a.rels.
func (a *archive) readLinksSliceInto(dst []relEntry, part string) (out []relEntry, ok bool) {
	f := a.relsFile(part)
	if f == nil {
		return dst, true
	}
	data, bp, err := a.readFilePooled(f)
	if err != nil {
		return nil, false
	}
	defer releaseZipBuf(bp)
	out = dst
	baseDir := baseDirOf(part)
	var sc xmlScanner
	sc.init(data, bp != nil)
	depth := 0
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF {
			break
		}
		switch kind {
		case xmlStart:
			depth++
			if depth == 2 && string(name) == "Relationship" {
				idB, typB, targetB, modeB := scanRelAttrs(attrs)
				if len(modeB) > 0 && equalFoldASCII(modeB, "External") {
					continue
				}
				out = append(out, relEntry{
					id:     xmlUnescapeString(idB),
					kind:   relKindBase(typB),
					target: resolveRelTarget(baseDir, targetB),
				})
			}
		case xmlEnd:
			depth--
		}
	}
	if sc.err != nil {
		return nil, false
	}
	return out, true
}

// readLinks parses the relationships of part without mutating a.rels (safe for concurrent readers).
func (a *archive) readLinks(part string) map[string]link {
	f := a.relsFile(part)
	if f == nil {
		return nil
	}
	data, bp, err := a.readFilePooled(f)
	if err != nil {
		return nil
	}
	defer releaseZipBuf(bp)
	out := make(map[string]link, 4)
	baseDir := baseDirOf(part)
	var sc xmlScanner
	sc.init(data, bp != nil)
	depth := 0
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF {
			break
		}
		switch kind {
		case xmlStart:
			depth++
			if depth == 2 && string(name) == "Relationship" {
				idB, typB, targetB, modeB := scanRelAttrs(attrs)
				if len(modeB) > 0 && equalFoldASCII(modeB, "External") {
					continue
				}
				out[xmlUnescapeString(idB)] = link{relKindBase(typB), resolveRelTarget(baseDir, targetB)}
			}
		case xmlEnd:
			depth--
		}
	}
	if sc.err != nil {
		return nil
	}
	return out
}

// links returns the relationships of part by ID, external ones left out. The package itself is the part "".
func (a *archive) links(part string) map[string]link {
	if cached, ok := a.rels[part]; ok {
		return cached
	}
	out := a.readLinks(part)
	a.rels[part] = out
	return out
}

// linked returns the first part that part has a relationship of kind to, "" for none.
func (a *archive) linked(part, kind string) string {
	for _, l := range a.links(part) {
		if l.kind == kind {
			return l.target
		}
	}
	return ""
}

// main returns the part the package opens with.
func (a *archive) main() (string, error) {
	if p := a.linked("", "officeDocument"); p != "" {
		return p, nil
	}
	return "", ErrNotDocument
}

// The helpers below find elements by local name: files in the strict variant of the format use other namespaces and any file may use other prefixes.

func child(e *etree.Element, names ...string) *etree.Element {
	for _, name := range names {
		if e == nil {
			return nil
		}
		var next *etree.Element
		for _, tok := range e.Child {
			if c, ok := tok.(*etree.Element); ok && c.Tag == name {
				next = c
				break
			}
		}
		e = next
	}
	return e
}

// attr returns the attribute of e by local name.
func attr(e *etree.Element, name string) string {
	if e != nil {
		for _, a := range e.Attr {
			if a.Key == name {
				return a.Value
			}
		}
	}
	return ""
}

// relAttr returns the attribute of e that names a relationship, which has the local name name and, unlike a plain attribute of that name, a prefix.
func relAttr(e *etree.Element, name string) string {
	if e != nil {
		for _, a := range e.Attr {
			if a.Key == name && a.Space != "" {
				return a.Value
			}
		}
	}
	return ""
}

// find returns the elements named name under e in document order, without the fallbacks that repeat content for older programs. It does not look inside the elements named in closed.
func find(e *etree.Element, name string, closed ...string) []*etree.Element {
	return findInto(nil, e, name, closed)
}

func findInto(out []*etree.Element, e *etree.Element, name string, closed []string) []*etree.Element {
	for _, tok := range e.Child {
		c, ok := tok.(*etree.Element)
		if !ok || c.Tag == "Fallback" {
			continue
		}
		if c.Tag == name {
			out = append(out, c)
		}
		if len(closed) == 0 || !slices.Contains(closed, c.Tag) {
			out = findInto(out, c, name, closed)
		}
	}
	return out
}
