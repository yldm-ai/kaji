package secrets

import (
	"cmp"
	"encoding/base64"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/cloudflare/ahocorasick"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// isURLUnreserved reports whether every byte in s is RFC 3986 unreserved ([A-Za-z0-9._~-]),
// for which url.QueryEscape, url.PathEscape, and url.UserPassword escaping are all identity no-ops.
func isURLUnreserved(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			continue
		}
		return false
	}
	return true
}

// Redactor replaces every registered secret value, and its common encodings, with protocol.RedactedMarker of the secret's name. A nil Redactor redacts nothing.
type Redactor struct {
	replacer     *strings.Replacer // tries the longest form first at every position, so the result is the leftmost and longest
	patterns     []string          // sorted longest-first for deterministic leftmost-longest replacement
	prefixes     []string          // deduplicated short prefixes (up to 8 bytes) for fast SIMD / Aho-Corasick prefiltering
	maxPrefixLen int
	acOnce       sync.Once
	ac           *ahocorasick.Matcher
	byFirst      [256][]int
	byLast       [256][]int
	inPattern    [256]uint8
	minLen       int
	maxLen       int
}

// NewRedactor builds the redactor for values by secret name, or nil when there are none. Each value is matched as written, in standard and URL base64 (padded and not) and URL-escaped. Where two forms overlap the longest wins, and where two secrets share a form the first name in order does.
func NewRedactor(values map[string]string) *Redactor {
	pairs := make([]namedValue, 0, len(values))
	for name, v := range values {
		pairs = append(pairs, namedValue{name: name, value: v})
	}
	return newRedactor(pairs)
}

// namedValue is one secret value; a name may have several, as when a workspace secret hides a project secret of the same name that can still be printed from elsewhere.
type namedValue struct{ name, value string }

func newRedactor(values []namedValue) *Redactor {
	sort.SliceStable(values, func(i, j int) bool { return values[i].name < values[j].name })
	owner := make(map[string]string, len(values)*4)
	addForm := func(f, name string) {
		if _, taken := owner[f]; !taken {
			owner[f] = name
		}
	}
	var vStack [256]byte
	for _, nv := range values {
		name, v := nv.name, nv.value
		if len(v) < protocol.MinSecretValueLen {
			continue
		}
		addForm(v, name)
		var vb []byte
		if len(v) <= len(vStack) {
			vb = vStack[:copy(vStack[:], v)]
		} else {
			vb = []byte(v)
		}
		b64Std := base64.StdEncoding.EncodeToString(vb)
		addForm(b64Std, name)
		rawStd := strings.TrimRight(b64Std, "=")
		if rawStd != b64Std {
			addForm(rawStd, name)
		}
		if strings.IndexByte(b64Std, '+') >= 0 || strings.IndexByte(b64Std, '/') >= 0 {
			b64URL := base64.URLEncoding.EncodeToString(vb)
			addForm(b64URL, name)
			rawURL := strings.TrimRight(b64URL, "=")
			if rawURL != b64URL {
				addForm(rawURL, name)
			}
		}
		if !isURLUnreserved(v) {
			if qe := url.QueryEscape(v); qe != v {
				addForm(qe, name)
			}
			if pe := url.PathEscape(v); pe != v {
				addForm(pe, name)
			}
			// The password of an address escapes other characters than a query or a path does.
			if up := strings.TrimPrefix(url.UserPassword("", v).String(), ":"); up != v {
				addForm(up, name)
			}
		}
	}
	if len(owner) == 0 {
		return nil
	}

	patterns := make([]string, 0, len(owner))
	for f := range owner {
		patterns = append(patterns, f)
	}
	slices.SortFunc(patterns, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
	})

	markerByName := make(map[string]string, len(values))
	oldnew := make([]string, 0, len(patterns)*2)
	r := &Redactor{
		patterns: patterns,
		minLen:   len(patterns[len(patterns)-1]),
		maxLen:   len(patterns[0]),
	}
	const maxPrefilterPrefixLen = 8
	var seenPfx map[string]struct{}
	for i, p := range patterns {
		name := owner[p]
		mk, ok := markerByName[name]
		if !ok {
			mk = protocol.RedactedMarker(name)
			markerByName[name] = mk
		}
		oldnew = append(oldnew, p, mk)
		r.byFirst[p[0]] = append(r.byFirst[p[0]], i)
		r.byLast[p[len(p)-1]] = append(r.byLast[p[len(p)-1]], i)
		for j := 0; j < len(p); j++ {
			r.inPattern[p[j]] = 1
		}
		pfxLen := min(len(p), maxPrefilterPrefixLen)
		pfx := p[:pfxLen]
		if len(r.prefixes) < 8 {
			if !slices.Contains(r.prefixes, pfx) {
				r.prefixes = append(r.prefixes, pfx)
				if pfxLen > r.maxPrefixLen {
					r.maxPrefixLen = pfxLen
				}
			}
		} else {
			if seenPfx == nil {
				seenPfx = make(map[string]struct{}, len(patterns))
				for _, ep := range r.prefixes {
					seenPfx[ep] = struct{}{}
				}
			}
			if _, exists := seenPfx[pfx]; !exists {
				seenPfx[pfx] = struct{}{}
				r.prefixes = append(r.prefixes, pfx)
				if pfxLen > r.maxPrefixLen {
					r.maxPrefixLen = pfxLen
				}
			}
		}
	}
	r.replacer = strings.NewReplacer(oldnew...)
	return r
}

func (r *Redactor) acMatcher() *ahocorasick.Matcher {
	r.acOnce.Do(func() {
		r.ac = ahocorasick.NewStringMatcher(r.prefixes)
	})
	return r.ac
}

// Redact returns s with every secret value masked.
func (r *Redactor) Redact(s string) string {
	if r == nil {
		return s
	}
	pos := r.firstMatch(s)
	if pos < 0 {
		return s
	}
	// firstMatch looks through the rest of the text for every prefix, so calling it once per match takes time that grows with the square of the text. The replacer goes through it once.
	return s[:pos] + r.replacer.Replace(s[pos:])
}

// RedactTail is Redact for what is left of a longer text whose beginning was dropped, which may start in the middle of a value.
func (r *Redactor) RedactTail(s string) string { return r.Redact(s[r.CutTail(s):]) }

// RedactAround is Redact for a text that lost its middle, or several, and has marker in the place of each: a value may have been cut on both sides of it.
func (r *Redactor) RedactAround(s, marker string) string {
	if r == nil || !strings.Contains(s, marker) {
		return r.Redact(s)
	}
	parts := strings.Split(s, marker)
	for i, p := range parts {
		if i < len(parts)-1 {
			p = p[:r.SafeCut(p)]
		}
		if i > 0 {
			p = p[r.CutTail(p):]
		}
		parts[i] = r.Redact(p)
	}
	return strings.Join(parts, marker)
}

// firstMatch returns the position of the first secret value in s, or -1.
func (r *Redactor) firstMatch(s string) int {
	limit := len(s) - r.minLen
	if limit < 0 {
		return -1
	}
	if len(r.prefixes) <= 4 {
		// Few unique prefixes: use Go stdlib SIMD strings.Index to jump straight to candidate positions.
		// next holds where each prefix comes next, len(s) when it does not: a prefix that many places share, such as "https://", must not make the others search the rest of the text again and again.
		var next [4]int
		for i := range r.prefixes {
			next[i] = -1
		}
		pos := 0
		for pos <= limit {
			best := len(s)
			for i, pfx := range r.prefixes {
				if next[i] < pos {
					next[i] = len(s)
					if idx := strings.Index(s[pos:], pfx); idx >= 0 {
						next[i] = pos + idx
					}
				}
				best = min(best, next[i])
			}
			if best > limit {
				return -1
			}
			for _, idx := range r.byFirst[s[best]] {
				if strings.HasPrefix(s[best:], r.patterns[idx]) {
					return best
				}
			}
			pos = best + 1
		}
		return -1
	}

	// Many diverse prefixes: run cloudflare/ahocorasick over stack-buffered chunks (zero heap allocs).
	ac := r.acMatcher()
	var buf [4096]byte
	overlap := max(r.maxPrefixLen-1, 0)
	step := len(buf) - overlap
	startOff := -1
	for off := 0; off < len(s); off += step {
		end := min(off+len(buf), len(s))
		n := copy(buf[:], s[off:end])
		if ac.Contains(buf[:n]) {
			startOff = off
			break
		}
		if end == len(s) {
			return -1
		}
	}
	if startOff < 0 {
		return -1
	}
	for i := startOff; i <= limit; i++ {
		for _, idx := range r.byFirst[s[i]] {
			if strings.HasPrefix(s[i:], r.patterns[idx]) {
				return i
			}
		}
	}
	return -1
}

// contains reports whether s holds a whole secret value. The replacer copies a text without any, and most texts have none.
func (r *Redactor) contains(s string) bool {
	return r.firstMatch(s) >= 0
}

// isCleanPiece reports whether s contains no complete secret pattern and no trailing proper prefix
// of any secret pattern, allowing Stream.Write to pass s through in a single zero-alloc scan.
func (r *Redactor) isCleanPiece(s string) bool {
	n := len(s)
	if n == 0 {
		return true
	}
	if r.contains(s) {
		return false
	}
	if r.inPattern[s[n-1]] == 0 {
		return true
	}
	tailStart := max(0, n-r.maxLen+1)
	for k := n - 2; k >= tailStart; k-- {
		if r.inPattern[s[k]] == 0 {
			tailStart = k + 1
			break
		}
	}
	for i := tailStart; i < n; i++ {
		bucket := r.byFirst[s[i]]
		if len(bucket) == 0 {
			continue
		}
		tail := s[i:n]
		for _, idx := range bucket {
			p := r.patterns[idx]
			if len(p) <= len(tail) {
				break
			}
			if strings.HasPrefix(p, tail) {
				return false
			}
		}
	}
	return true
}

// RedactDetail masks secrets in every text of a tool call detail, its raw input included, and returns a copy; nil stays nil.
func (r *Redactor) RedactDetail(d *protocol.ToolCallDetail) *protocol.ToolCallDetail {
	if r == nil || d == nil {
		return d
	}
	out := *d
	out.Command = r.Redact(out.Command)
	out.Cwd = r.Redact(out.Cwd)
	out.Output = r.Redact(out.Output)
	out.FilePath = r.Redact(out.FilePath)
	out.OldString = r.Redact(out.OldString)
	out.NewString = r.Redact(out.NewString)
	out.Content = r.Redact(out.Content)
	out.Query = r.Redact(out.Query)
	out.URL = r.Redact(out.URL)
	out.Description = r.Redact(out.Description)
	out.RawInput = r.RedactMap(d.RawInput)
	return &out
}

// RedactMap masks secrets in every string of a decoded JSON object and returns a copy; nil stays nil.
func (r *Redactor) RedactMap(m map[string]any) map[string]any {
	if r == nil || m == nil {
		return m
	}
	out, _ := r.redactValue(m).(map[string]any)
	return out
}

// redactValue masks the strings of a decoded JSON value, copying maps and slices.
func (r *Redactor) redactValue(v any) any {
	switch t := v.(type) {
	case string:
		return r.Redact(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = r.redactValue(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = r.redactValue(x)
		}
		return out
	}
	return v
}

// Stream redacts text that arrives in pieces, such as a session's streamed reply, so a value split across pieces is still masked. Write holds back the end of what it was given while it could be the start of a value, and Flush releases it when the text ends.
type Stream struct {
	r     *Redactor
	carry string
}

// NewStream starts a stream over r; a nil Redactor's stream passes text through.
func (r *Redactor) NewStream() *Stream { return &Stream{r: r} }

// Write takes the next piece and returns the redacted text that is safe to show now, which may be empty.
func (st *Stream) Write(piece string) string {
	if st.r == nil {
		return piece
	}
	if piece == "" {
		return ""
	}
	if st.carry == "" {
		if len(piece) < st.r.minLen && st.r.inPattern[piece[len(piece)-1]] == 0 {
			return piece
		}
		if st.r.isCleanPiece(piece) {
			return piece
		}
		cut := st.r.SafeCut(piece)
		st.carry = piece[cut:]
		if cut == 0 {
			return ""
		}
		return st.r.Redact(piece[:cut])
	}
	pending := st.carry + piece
	cut := st.r.SafeCut(pending)
	st.carry = pending[cut:]
	if cut == 0 {
		return ""
	}
	return st.r.Redact(pending[:cut])
}

// WriteTo feeds a byte slice into the stream and passes the safe-to-emit redacted text to emit.
func (st *Stream) WriteTo(piece []byte, emit func(string)) {
	if len(piece) == 0 {
		return
	}
	if st.r == nil {
		emit(string(piece))
		return
	}
	if st.carry == "" {
		s := string(piece)
		if (len(s) < st.r.minLen && st.r.inPattern[s[len(s)-1]] == 0) || st.r.isCleanPiece(s) {
			emit(s)
			return
		}
		cut := st.r.SafeCut(s)
		if cut < len(s) {
			st.carry = s[cut:]
		}
		if cut == 0 {
			return
		}
		emit(st.r.Redact(s[:cut]))
		return
	}
	pending := st.carry + string(piece)
	cut := st.r.SafeCut(pending)
	st.carry = pending[cut:]
	if cut == 0 {
		return
	}
	emit(st.r.Redact(pending[:cut]))
}

// Flush returns the redacted text Write held back.
func (st *Stream) Flush() string {
	rest := st.carry
	st.carry = ""
	if st.r == nil || rest == "" {
		return rest
	}
	return st.r.Redact(rest)
}

// SafeCut is the length of the prefix of s that redacts the same whatever follows s: it ends before any tail of s that could begin a value still arriving, and before any whole value that would cross it.
func (r *Redactor) SafeCut(s string) int {
	cut := len(s)
	if r == nil || cut == 0 {
		return cut
	}
	if r.inPattern[s[cut-1]] == 0 {
		return cut
	}
	start := max(0, cut-r.maxLen+1)
	for k := cut - 2; k >= start; k-- {
		if r.inPattern[s[k]] == 0 {
			start = k + 1
			break
		}
	}
	for i := start; i < cut; i++ {
		bucket := r.byFirst[s[i]]
		if len(bucket) == 0 {
			continue
		}
		tail := s[i:cut]
		for _, idx := range bucket {
			p := r.patterns[idx]
			if len(p) <= len(tail) {
				break
			}
			if strings.HasPrefix(p, tail) {
				cut = i
				goto foundPrefix
			}
		}
	}
	return cut
foundPrefix:
	return r.ValueStart(s, cut)
}

// ValueStart is where the secret value begins that i lies inside of in s, and i when it lies in none.
func (r *Redactor) ValueStart(s string, i int) int {
	if r == nil || i <= 0 || i >= len(s) {
		return i
	}
	n := len(s)
	for {
		if i <= 0 || r.inPattern[s[i]] == 0 || r.inPattern[s[i-1]] == 0 {
			return i
		}
		start := max(0, i-r.maxLen+1)
		for k := i - 2; k >= start; k-- {
			if r.inPattern[s[k]] == 0 {
				start = k + 1
				break
			}
		}
		end := min(n, i+r.maxLen-1)
		if !r.contains(s[start:end]) {
			return i
		}
		moved := false
		for pos := start; pos < i; pos++ {
			bucket := r.byFirst[s[pos]]
			if len(bucket) == 0 {
				continue
			}
			minNeed := i - pos + 1
			maxAvail := n - pos
			for _, idx := range bucket {
				p := r.patterns[idx]
				if len(p) < minNeed {
					break
				}
				if len(p) <= maxAvail && strings.HasPrefix(s[pos:], p) {
					i = pos
					moved = true
					break
				}
			}
			if moved {
				break
			}
		}
		if !moved {
			return i
		}
	}
}

// CutTail is the length of the longest beginning of s that could be the end of a value whose first part was dropped. It never ends inside of a whole value, whose other part would no longer be recognized.
func (r *Redactor) CutTail(s string) int {
	if r == nil || len(s) == 0 {
		return 0
	}
	maxN := min(r.maxLen-1, len(s))
	for k := 0; k < maxN; k++ {
		if r.inPattern[s[k]] == 0 {
			maxN = k
			break
		}
	}
	if maxN == 0 {
		return 0
	}
	for n := maxN; n > 0; n-- {
		bucket := r.byLast[s[n-1]]
		if len(bucket) == 0 {
			continue
		}
		head := s[:n]
		for _, idx := range bucket {
			p := r.patterns[idx]
			if len(p) <= n {
				break
			}
			if strings.HasSuffix(p, head) {
				return r.ValueStart(s, n)
			}
		}
	}
	return 0
}
