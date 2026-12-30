// Package diffrank orders a diff's changed files by how much they explain the change: entry points and the largest hand-written changes first, then interface and schema files, tests beside the sources they cover, docs, and generated files last.
package diffrank

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Reading tiers, most explanatory first.
const (
	tierEntry = iota
	tierSource
	tierInterface
	tierTest
	tierDocs
	tierGenerated
)

// asciiLower returns c lowercased if it is an ASCII uppercase letter.
func asciiLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// equalFoldASCII reports whether s equals lower (which must be all lowercase ASCII).
func equalFoldASCII(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if asciiLower(s[i]) != lower[i] {
			return false
		}
	}
	return true
}

// hasSuffixFoldASCII reports whether s ends with lower (all lowercase ASCII).
func hasSuffixFoldASCII(s, lower string) bool {
	if len(s) < len(lower) {
		return false
	}
	return equalFoldASCII(s[len(s)-len(lower):], lower)
}

// hasPrefixFoldASCII reports whether s starts with lower (all lowercase ASCII).
func hasPrefixFoldASCII(s, lower string) bool {
	if len(s) < len(lower) {
		return false
	}
	return equalFoldASCII(s[:len(lower)], lower)
}

// containsFoldASCII reports whether s contains lower (all lowercase ASCII).
func containsFoldASCII(s, lower string) bool {
	n := len(lower)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lower[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if asciiLower(s[i]) == first && equalFoldASCII(s[i:i+n], lower) {
			return true
		}
	}
	return false
}

// splitDirBaseIdx returns the index of the last path separator before the trimmed end
// (-1 if none) and the trimmed end length without trailing slashes.
func splitDirBaseIdx(p string) (slash, end int32) {
	e := len(p)
	for e > 0 && (p[e-1] == '/' || p[e-1] == '\\') {
		e--
	}
	if e == 0 {
		return -1, 0
	}
	for i := e - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			return int32(i), int32(e)
		}
	}
	return -1, int32(e)
}

// splitDirBase splits p into its directory portion (without trailing slash, "" if none) and base name,
// handling both '/' and '\\' separators without allocating.
func splitDirBase(p string) (dir, base string) {
	slash, end := splitDirBaseIdx(p)
	if end == 0 {
		return "", ""
	}
	if slash < 0 {
		return "", p[:end]
	}
	return p[:slash], p[slash+1 : end]
}

// lastDot returns the index of the last '.' in base, or -1 if none.
func lastDot(base string) int {
	for i := len(base) - 1; i >= 0; i-- {
		if base[i] == '.' {
			return i
		}
	}
	return -1
}

// pathExt returns the extension of base (including leading '.'), or "".
func pathExt(base string) string {
	if dot := lastDot(base); dot >= 0 {
		return base[dot:]
	}
	return ""
}

// dirHasTestSegment reports whether any segment in dir is "test", "tests", or "__tests__" (case-insensitive).
func dirHasTestSegment(dir string) bool {
	for start := 0; start < len(dir); {
		end := start
		for end < len(dir) && dir[end] != '/' && dir[end] != '\\' {
			end++
		}
		seg := dir[start:end]
		if equalFoldASCII(seg, "test") || equalFoldASCII(seg, "tests") || equalFoldASCII(seg, "__tests__") {
			return true
		}
		start = end + 1
	}
	return false
}

// dirHasSegment2 reports whether any segment in dir equals a or b (case-insensitive).
func dirHasSegment2(dir, a, b string) bool {
	for start := 0; start < len(dir); {
		end := start
		for end < len(dir) && dir[end] != '/' && dir[end] != '\\' {
			end++
		}
		seg := dir[start:end]
		if equalFoldASCII(seg, a) || equalFoldASCII(seg, b) {
			return true
		}
		start = end + 1
	}
	return false
}

// dirHasExactSegment reports whether any segment in dir equals target exactly.
func dirHasExactSegment(dir, target string) bool {
	for start := 0; start < len(dir); {
		end := start
		for end < len(dir) && dir[end] != '/' && dir[end] != '\\' {
			end++
		}
		if dir[start:end] == target {
			return true
		}
		start = end + 1
	}
	return false
}

// IsTestPath reports whether a changed file is a test: *_test.go, *.test.* and *.spec.*, and anything under a test, tests or __tests__ folder (t3code useHideTestFiles).
func IsTestPath(p string) bool {
	dir, base := splitDirBase(p)
	if len(base) >= 8 && (base[len(base)-1]|0x20) == 'o' && hasSuffixFoldASCII(base, "_test.go") {
		return true
	}
	if dot := lastDot(base); dot > 0 && strings.IndexByte(base[:dot], '.') >= 0 {
		if containsFoldASCII(base, ".test.") || containsFoldASCII(base, ".spec.") {
			return true
		}
	}
	return dirHasTestSegment(dir)
}

const (
	dirFlagTest uint8 = 1 << iota
	dirFlagDoc
	dirFlagInterface
	dirFlagCmd
)

// scanDirFlags inspects all slash-separated segments of dir in a single pass.
func scanDirFlags(dir string) uint8 {
	var flags uint8
	for start := 0; start < len(dir); {
		end := start
		for end < len(dir) && dir[end] != '/' && dir[end] != '\\' {
			end++
		}
		seg := dir[start:end]
		switch len(seg) {
		case 3:
			if seg == "cmd" {
				flags |= dirFlagCmd
			} else if equalFoldASCII(seg, "doc") {
				flags |= dirFlagDoc
			}
		case 4:
			if equalFoldASCII(seg, "test") {
				flags |= dirFlagTest
			} else if equalFoldASCII(seg, "docs") {
				flags |= dirFlagDoc
			}
		case 5:
			if equalFoldASCII(seg, "tests") {
				flags |= dirFlagTest
			} else if equalFoldASCII(seg, "proto") {
				flags |= dirFlagInterface
			}
		case 9:
			if equalFoldASCII(seg, "__tests__") {
				flags |= dirFlagTest
			}
		case 10:
			if equalFoldASCII(seg, "migrations") {
				flags |= dirFlagInterface
			}
		}
		start = end + 1
	}
	return flags
}

// splitStemExt splits base into its stem and extension (including leading '.').
func splitStemExt(base string) (stem, ext string) {
	ext = pathExt(base)
	return base[:len(base)-len(ext)], ext
}

// testSubjectParts returns the source (stem, ext) pair for test file base without allocating.
func testSubjectParts(base string) (stem, ext string) {
	ext = pathExt(base)
	s := base[:len(base)-len(ext)]
	if trimmed, ok := strings.CutSuffix(s, ".test"); ok {
		return trimmed, ext
	}
	if trimmed, ok := strings.CutSuffix(s, ".spec"); ok {
		return trimmed, ext
	}
	if trimmed, ok := strings.CutSuffix(s, "_test"); ok {
		return trimmed, ext
	}
	if trimmed, ok := strings.CutPrefix(s, "test_"); ok {
		return trimmed, ext
	}
	return s, ext
}

func isDocExt(ext string) bool {
	switch len(ext) {
	case 3:
		return equalFoldASCII(ext, ".md")
	case 4:
		return equalFoldASCII(ext, ".mdx") || equalFoldASCII(ext, ".rst") || equalFoldASCII(ext, ".txt")
	case 5:
		return equalFoldASCII(ext, ".adoc")
	}
	return false
}

func isInterfaceExt(ext string) bool {
	switch len(ext) {
	case 4:
		return equalFoldASCII(ext, ".gql") || equalFoldASCII(ext, ".fbs")
	case 5:
		return equalFoldASCII(ext, ".avsc") || equalFoldASCII(ext, ".avdl")
	case 6:
		return equalFoldASCII(ext, ".proto") || equalFoldASCII(ext, ".capnp")
	case 7:
		return equalFoldASCII(ext, ".thrift") || equalFoldASCII(ext, ".smithy")
	case 8:
		return equalFoldASCII(ext, ".graphql")
	}
	return false
}

func isEntryStem(stem string) bool {
	switch len(stem) {
	case 3:
		return equalFoldASCII(stem, "app") || equalFoldASCII(stem, "cli")
	case 4:
		return equalFoldASCII(stem, "main")
	case 5:
		return equalFoldASCII(stem, "index")
	case 6:
		return equalFoldASCII(stem, "server")
	}
	return false
}

func tierOfSplit(generated bool, dir, base string) int {
	return tierOfSplitWithDot(generated, dir, base, lastDot(base))
}

func tierOfSplitWithDot(generated bool, dir, base string, dot int) int {
	if generated {
		return tierGenerated
	}
	if len(base) >= 8 && (base[len(base)-1]|0x20) == 'o' && hasSuffixFoldASCII(base, "_test.go") {
		return tierTest
	}
	hasInnerDot := dot > 0 && strings.IndexByte(base[:dot], '.') >= 0
	if hasInnerDot && (containsFoldASCII(base, ".test.") || containsFoldASCII(base, ".spec.")) {
		return tierTest
	}
	dflags := scanDirFlags(dir)
	if dflags&dirFlagTest != 0 {
		return tierTest
	}
	var stem, ext string
	if dot >= 0 {
		stem, ext = base[:dot], base[dot:]
	} else {
		stem = base
	}
	if isDocExt(ext) || dflags&dirFlagDoc != 0 {
		return tierDocs
	}
	if isInterfaceExt(ext) || (hasInnerDot && hasSuffixFoldASCII(base, ".d.ts")) || hasPrefixFoldASCII(base, "openapi") || hasPrefixFoldASCII(base, "swagger") || containsFoldASCII(base, "schema") || dflags&dirFlagInterface != 0 {
		return tierInterface
	}
	if isEntryStem(stem) || dflags&dirFlagCmd != 0 {
		return tierEntry
	}
	return tierSource
}

// Kind is what a changed file is to a reviewer.
type Kind int

// The kinds, in the order a summary of a change lists them.
const (
	KindCode Kind = iota
	KindTests
	KindGenerated
	KindDocuments
)

// KindOf sorts the changed file at p by its path, by the rules Heuristic orders with. generated says that the daemon marked it as generated.
func KindOf(p string, generated bool) Kind {
	dir, base := splitDirBase(p)
	switch tierOfSplit(generated, dir, base) {
	case tierGenerated:
		return KindGenerated
	case tierTest:
		return KindTests
	case tierDocs:
		return KindDocuments
	}
	return KindCode
}

type fileSplitMeta struct {
	slash int32
	end   int32
	tier  uint8
}

// rankKey is pointer-free and 8 bytes wide so per-tier sorting avoids GC write barriers
// and keeps 8 entries per cache line instead of 2.
type rankKey struct {
	lines   int32
	origIdx int32
}

const maxPooledHeuristicFiles = 8192

type heuristicScratch struct {
	meta   []fileSplitMeta
	keys   []rankKey
	links  []int32
	paired []bool
	byStem map[string]int32
}

var heuristicScratchPool = sync.Pool{
	New: func() any {
		return &heuristicScratch{}
	},
}

func putHeuristicScratch(sc *heuristicScratch, n int) {
	if sc.byStem != nil {
		clear(sc.byStem)
	}
	if cap(sc.meta) > maxPooledHeuristicFiles {
		sc.meta = nil
	}
	if cap(sc.keys) > maxPooledHeuristicFiles {
		sc.keys = nil
	}
	if cap(sc.links) > 4*maxPooledHeuristicFiles {
		sc.links = nil
	}
	if cap(sc.paired) > maxPooledHeuristicFiles {
		sc.paired = nil
	}
	if n > maxPooledHeuristicFiles {
		sc.byStem = nil
	}
	heuristicScratchPool.Put(sc)
}

func fileBaseWithMeta(p string, m fileSplitMeta) string {
	if m.end == 0 {
		return path.Base(p)
	}
	return p[m.slash+1 : m.end]
}

func fileDirWithMeta(p string, m fileSplitMeta) string {
	if m.end == 0 {
		return path.Dir(p)
	}
	if m.slash < 0 {
		return ""
	}
	return p[:m.slash]
}

// Heuristic orders files by tier; within a tier the larger change comes first, then the path. Each test follows the source file it covers when that file changed too.
func Heuristic(files []protocol.CheckoutDiffRankFile) []string {
	n := len(files)
	if n == 0 {
		return []string{}
	}
	const numTiers = tierGenerated + 1
	sc := heuristicScratchPool.Get().(*heuristicScratch)
	if cap(sc.meta) < n {
		sc.meta = make([]fileSplitMeta, n)
	} else {
		sc.meta = sc.meta[:n]
	}
	meta := sc.meta

	var tierCounts [numTiers]int
	for i, f := range files {
		slash, end := splitDirBaseIdx(f.Path)
		var dir, base string
		if end > 0 {
			if slash >= 0 {
				dir = f.Path[:slash]
			}
			base = f.Path[slash+1 : end]
		}
		t := uint8(tierOfSplit(f.Generated, dir, base))
		meta[i] = fileSplitMeta{slash: slash, end: end, tier: t}
		tierCounts[t]++
	}
	var tierStart [numTiers]int
	var tierWrite [numTiers]int
	off := 0
	for t := range numTiers {
		tierStart[t] = off
		tierWrite[t] = off
		off += tierCounts[t]
	}

	if cap(sc.keys) < n {
		sc.keys = make([]rankKey, n)
	} else {
		sc.keys = sc.keys[:n]
	}
	keys := sc.keys
	for i, f := range files {
		t := meta[i].tier
		pos := tierWrite[t]
		tierWrite[t] = pos + 1
		keys[pos] = rankKey{
			lines:   int32(f.Additions + f.Deletions),
			origIdx: int32(i),
		}
	}
	// Sort each tier bucket independently using total order (lines desc, path asc, origIdx asc).
	cmpBucket := func(a, b rankKey) int {
		if a.lines != b.lines {
			if a.lines > b.lines {
				return -1
			}
			return 1
		}
		ap, bp := files[a.origIdx].Path, files[b.origIdx].Path
		if ap < bp {
			return -1
		}
		if ap > bp {
			return 1
		}
		return cmp.Compare(a.origIdx, b.origIdx)
	}
	for t := range numTiers {
		if tierCounts[t] > 1 {
			s := tierStart[t]
			slices.SortFunc(keys[s:s+tierCounts[t]], cmpBucket)
		}
	}

	sourceCount := tierCounts[tierEntry] + tierCounts[tierSource] + tierCounts[tierInterface]
	testCount := tierCounts[tierTest]
	if testCount == 0 || sourceCount == 0 {
		out := make([]string, n)
		for i := range keys {
			out[i] = files[keys[i].origIdx].Path
		}
		putHeuristicScratch(sc, n)
		return out
	}

	// Because keys is bucketed by ascending tier:
	//   [0, sourceCount)                      = tierEntry, tierSource, tierInterface
	//   [sourceCount, sourceCount+testCount)  = tierTest
	//   [sourceCount+testCount, n)            = tierDocs, tierGenerated
	// Pair each test with a changed source of the same base name, preferring one in the same folder.
	// Keying by stem (16-byte string) and verifying ext on the tiny linked-list chain avoids any
	// string concatenation or unsafe view when stripping test suffixes.
	linkNeed := 4*sourceCount + testCount
	if cap(sc.links) < linkNeed {
		sc.links = make([]int32, linkNeed)
	} else {
		sc.links = sc.links[:linkNeed]
		clear(sc.links)
	}
	links := sc.links
	baseTail := links[:sourceCount]
	sameStemNext := links[sourceCount : 2*sourceCount]
	head := links[2*sourceCount : 3*sourceCount]
	tail := links[3*sourceCount : 4*sourceCount]
	next := links[4*sourceCount:]

	if sc.byStem == nil {
		sc.byStem = make(map[string]int32, sourceCount)
	}
	byStem := sc.byStem
	for i := range sourceCount {
		idx := keys[i].origIdx
		stem, _ := splitStemExt(fileBaseWithMeta(files[idx].Path, meta[idx]))
		if first, exists := byStem[stem]; !exists {
			byStem[stem] = int32(i)
			baseTail[i] = int32(i)
		} else {
			prevTail := baseTail[first]
			sameStemNext[prevTail] = int32(i + 1)
			baseTail[first] = int32(i)
		}
	}

	if cap(sc.paired) < testCount {
		sc.paired = make([]bool, testCount)
	} else {
		sc.paired = sc.paired[:testCount]
		clear(sc.paired)
	}
	paired := sc.paired
	testEnd := sourceCount + testCount
	anyPaired := false
	for i := sourceCount; i < testEnd; i++ {
		idx := keys[i].origIdx
		p := files[idx].Path
		m := meta[idx]
		subjStem, subjExt := testSubjectParts(fileBaseWithMeta(p, m))
		first, ok := byStem[subjStem]
		if !ok {
			continue
		}
		fDir := fileDirWithMeta(p, m)
		srcIdx := -1
		for cur := int(first) + 1; cur != 0; cur = int(sameStemNext[cur-1]) {
			cand := cur - 1
			cIdx := keys[cand].origIdx
			cp := files[cIdx].Path
			cm := meta[cIdx]
			if pathExt(fileBaseWithMeta(cp, cm)) != subjExt {
				continue
			}
			if srcIdx < 0 {
				srcIdx = cand
			}
			if fileDirWithMeta(cp, cm) == fDir {
				srcIdx = cand
				break
			}
		}
		if srcIdx < 0 {
			continue
		}
		anyPaired = true
		ti := i - sourceCount
		paired[ti] = true
		if head[srcIdx] == 0 {
			head[srcIdx] = int32(i + 1)
			tail[srcIdx] = int32(i + 1)
		} else {
			next[int(tail[srcIdx])-1-sourceCount] = int32(i + 1)
			tail[srcIdx] = int32(i + 1)
		}
	}

	if !anyPaired {
		out := make([]string, n)
		for i := range keys {
			out[i] = files[keys[i].origIdx].Path
		}
		putHeuristicScratch(sc, n)
		return out
	}

	out := make([]string, 0, n)
	for i := range sourceCount {
		out = append(out, files[keys[i].origIdx].Path)
		for cur := head[i]; cur != 0; cur = next[int(cur)-1-sourceCount] {
			out = append(out, files[keys[cur-1].origIdx].Path)
		}
	}
	for i := sourceCount; i < testEnd; i++ {
		if !paired[i-sourceCount] {
			out = append(out, files[keys[i].origIdx].Path)
		}
	}
	for i := testEnd; i < n; i++ {
		out = append(out, files[keys[i].origIdx].Path)
	}
	putHeuristicScratch(sc, n)
	return out
}

// CheckPermutation reports how order fails to list every one of paths exactly once.
func CheckPermutation(order, paths []string) []string {
	want := make(map[string]bool, len(paths))
	for _, p := range paths {
		want[p] = true
	}
	var errs []string
	seen := make(map[string]bool, len(order))
	for _, p := range order {
		switch {
		case !want[p]:
			errs = append(errs, fmt.Sprintf("paths: %q is not one of the changed files", p))
		case seen[p]:
			errs = append(errs, fmt.Sprintf("paths: %q is listed more than once", p))
		}
		seen[p] = true
	}
	for _, p := range paths {
		if !seen[p] {
			errs = append(errs, fmt.Sprintf("paths: %q is missing", p))
		}
	}
	return errs
}
