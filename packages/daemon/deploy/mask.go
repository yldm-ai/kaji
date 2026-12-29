//go:build !js

package deploy

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/charmbracelet/x/ansi"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/nsgo-dev/nsgo-deployer/platform/dockerhost"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxLineBytes cuts a log line that would not be read by anyone.
const maxLineBytes = 64 << 10

// mask makes text from project files, platforms and apps fit to leave the daemon. The values it hides are the workspace's secrets and what was added, which can be credentials that Kaji does not store.
//
// The names of the app, its targets and its releases do not go through it, as a client sends them back, and neither does the destination: a person has to see which server a plan changes, and two of them must not look the same. None of these is a credential, although a secret such as a user's name can have the same value. They are only made printable.
type mask struct {
	// workspace is asked every time, as a secret can be added while an app's logs are followed.
	workspace func() *secrets.Redactor

	mu       sync.Mutex
	values   map[string]string // by the name shown in place of the value
	hasAdded atomic.Bool
	added    atomic.Pointer[secrets.Redactor] // nil until the values are needed
}

func (s *Service) newMask(workspaceID string) *mask {
	return &mask{workspace: func() *secrets.Redactor { return s.Redactor(workspaceID) }, values: map[string]string{}}
}

// add hides value, also after another one of the same name was added, such as a login's next token. Logs are read line by line, so the lines of a key are hidden one by one too.
func (m *mask) add(name, value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addValue(name, value)
	if strings.Contains(value, "\n") {
		for line := range strings.Lines(value) {
			if line = strings.TrimSpace(line); len(line) >= 8 && !strings.HasPrefix(line, "-----") {
				m.addValue(name, line)
			}
		}
	}
}

func (m *mask) addValue(name, value string) {
	name = strings.ToUpper(name)
	key := name
	for i := 2; ; i++ {
		known, taken := m.values[key]
		if known == value {
			return
		}
		if !taken {
			break
		}
		key = name + "_" + strconv.Itoa(i)
	}
	m.values[key] = value
	m.added.Store(nil)
	m.hasAdded.Store(true)
}

func (m *mask) addedRedactor() *secrets.Redactor {
	if !m.hasAdded.Load() {
		return nil
	}
	added := m.added.Load()
	if added != nil {
		return added
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	added = m.added.Load()
	if added == nil {
		added = secrets.NewRedactor(m.values)
		m.added.Store(added)
	}
	return added
}

func redactAndPrint(ws, added *secrets.Redactor, s, keep string) string {
	s = ws.Redact(s)
	if added != nil {
		s = added.Redact(s)
	}
	return printable(s, keep)
}

// text hides the values and shows every character that would not appear as itself as an escape, except those in keep: a control or bidirectional character could reorder or hide a part of a plan that a person is about to confirm.
func (m *mask) text(s, keep string) string {
	return redactAndPrint(m.workspace(), m.addedRedactor(), s, keep)
}

func (m *mask) line(s string) string { return m.text(s, "\t") }

func (m *mask) lines(in []string) []string {
	if len(in) == 0 {
		return make([]string, 0)
	}
	ws, added := m.workspace(), m.addedRedactor()
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = redactAndPrint(ws, added, s, "\t")
	}
	return out
}

const (
	swarOnes  = 0x0101010101010101
	swarHigh  = 0x8080808080808080
	swarSpace = 0x2020202020202020
	swarESC   = 0x1b1b1b1b1b1b1b1b
	swarDEL   = 0x7f7f7f7f7f7f7f7f
)

func needsANSIStrip(s string) bool {
	n := len(s)
	i := 0
	if n >= 8 {
		b := unsafe.Slice(unsafe.StringData(s), n)
		for ; i+8 <= n; i += 8 {
			w := binary.LittleEndian.Uint64(b[i : i+8])
			if w&swarHigh != 0 {
				return true
			}
			x := w ^ swarESC
			if (x-swarOnes)&^x&swarHigh != 0 {
				return true
			}
		}
	}
	for ; i < n; i++ {
		if c := s[i]; c == 0x1b || c >= 0x80 {
			return true
		}
	}
	return false
}

// output is line for what an app printed, which often holds colors.
func (m *mask) output(s string) string {
	end := len(s)
	for end > 0 && (s[end-1] == '\r' || s[end-1] == '\n') {
		end--
	}
	s = s[:end]
	if needsANSIStrip(s) {
		s = ansi.Strip(s)
	}
	s = m.line(s)
	if len(s) <= maxLineBytes {
		return s
	}
	cut := maxLineBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// json is text for every key and value of a JSON document. One that is none has no answer.
func (m *mask) json(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return maskJSON(m.workspace(), m.addedRedactor(), raw)
}

func maskJSONFallback(ws, added *secrets.Redactor, raw json.RawMessage) json.RawMessage {
	in := json.NewDecoder(bytes.NewReader(raw))
	in.UseNumber()
	var v any
	if in.Decode(&v) != nil {
		return nil
	}
	out, err := json.Marshal(maskValue(ws, added, v))
	if err != nil {
		return nil
	}
	return out
}

type maskJSONKV struct {
	key   string
	start int
	end   int
}

type maskJSONState struct {
	dec     jsontext.Decoder
	enc     jsontext.Encoder
	outBuf  bytes.Buffer
	valBufs []bytes.Buffer
	kvPool  []maskJSONKV
}

var maskJSONPool = sync.Pool{
	New: func() any {
		st := &maskJSONState{
			kvPool: make([]maskJSONKV, 0, 32),
		}
		st.outBuf.Grow(1024)
		return st
	},
}

func (st *maskJSONState) maskValueTo(enc *jsontext.Encoder, ws, added *secrets.Redactor, depth int) error {
	switch st.dec.PeekKind() {
	case '"':
		tok, err := st.dec.ReadToken()
		if err != nil {
			return err
		}
		return enc.WriteToken(jsontext.String(redactAndPrint(ws, added, tok.String(), "\n\t")))
	case 'n', 't', 'f', '0':
		val, err := st.dec.ReadValue()
		if err != nil {
			return err
		}
		return enc.WriteValue(val)
	case '[':
		if _, err := st.dec.ReadToken(); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.BeginArray); err != nil {
			return err
		}
		for st.dec.PeekKind() != ']' {
			if err := st.maskValueTo(enc, ws, added, depth); err != nil {
				return err
			}
		}
		if _, err := st.dec.ReadToken(); err != nil {
			return err
		}
		return enc.WriteToken(jsontext.EndArray)
	case '{':
		if _, err := st.dec.ReadToken(); err != nil {
			return err
		}
		if st.dec.PeekKind() == '}' {
			if _, err := st.dec.ReadToken(); err != nil {
				return err
			}
			if err := enc.WriteToken(jsontext.BeginObject); err != nil {
				return err
			}
			return enc.WriteToken(jsontext.EndObject)
		}
		for len(st.valBufs) <= depth {
			st.valBufs = append(st.valBufs, bytes.Buffer{})
		}
		vbuf := &st.valBufs[depth]
		vbuf.Reset()
		kvBase := len(st.kvPool)
		defer func() {
			clear(st.kvPool[kvBase:])
			st.kvPool = st.kvPool[:kvBase]
		}()
		var subEnc jsontext.Encoder
		for st.dec.PeekKind() != '}' {
			ktok, err := st.dec.ReadToken()
			if err != nil {
				return err
			}
			kMasked := redactAndPrint(ws, added, ktok.String(), "\t")
			vStart := vbuf.Len()
			subEnc.Reset(vbuf,
				jsontext.AllowDuplicateNames(true),
				jsontext.EscapeForHTML(true),
				jsontext.EscapeForJS(true),
				jsontext.AllowInvalidUTF8(true),
			)
			if err := st.maskValueTo(&subEnc, ws, added, depth+1); err != nil {
				return err
			}
			vb := vbuf.Bytes()
			if len(vb) > vStart && vb[len(vb)-1] == '\n' {
				vbuf.Truncate(len(vb) - 1)
			}
			st.kvPool = append(st.kvPool, maskJSONKV{
				key:   kMasked,
				start: vStart,
				end:   vbuf.Len(),
			})
		}
		if _, err := st.dec.ReadToken(); err != nil {
			return err
		}
		entries := st.kvPool[kvBase:]
		if len(entries) > 1 {
			sorted := true
			for j := 1; j < len(entries); j++ {
				if entries[j-1].key >= entries[j].key {
					sorted = false
					break
				}
			}
			if !sorted {
				slices.SortStableFunc(entries, func(a, b maskJSONKV) int {
					return strings.Compare(a.key, b.key)
				})
				w := 0
				for j := 0; j < len(entries); j++ {
					if j+1 < len(entries) && entries[j].key == entries[j+1].key {
						continue
					}
					entries[w] = entries[j]
					w++
				}
				entries = entries[:w]
			}
		}
		vb := vbuf.Bytes()
		if err := enc.WriteToken(jsontext.BeginObject); err != nil {
			return err
		}
		for _, kv := range entries {
			if err := enc.WriteToken(jsontext.String(kv.key)); err != nil {
				return err
			}
			if err := enc.WriteValue(jsontext.Value(vb[kv.start:kv.end])); err != nil {
				return err
			}
		}
		return enc.WriteToken(jsontext.EndObject)
	default:
		_, err := st.dec.ReadToken()
		return err
	}
}

func maskJSON(ws, added *secrets.Redactor, raw json.RawMessage) json.RawMessage {
	st := maskJSONPool.Get().(*maskJSONState)
	st.outBuf.Reset()
	st.kvPool = st.kvPool[:0]
	defer func() {
		clear(st.kvPool[:cap(st.kvPool)])
		if st.outBuf.Cap() <= 256<<10 {
			for i := range st.valBufs {
				if st.valBufs[i].Cap() > 256<<10 {
					st.valBufs[i] = bytes.Buffer{}
				} else {
					st.valBufs[i].Reset()
				}
			}
			maskJSONPool.Put(st)
		}
	}()
	st.dec.Reset(bytes.NewBuffer(raw),
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	st.enc.Reset(&st.outBuf,
		jsontext.AllowDuplicateNames(true),
		jsontext.EscapeForHTML(true),
		jsontext.EscapeForJS(true),
		jsontext.AllowInvalidUTF8(true),
	)
	if err := st.maskValueTo(&st.enc, ws, added, 0); err != nil {
		return nil
	}
	out := st.outBuf.Bytes()
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return bytes.Clone(out)
}

func maskValue(ws, added *secrets.Redactor, v any) any {
	switch v := v.(type) {
	case string:
		return redactAndPrint(ws, added, v, "\n\t")
	case []any:
		for i := range v {
			v[i] = maskValue(ws, added, v[i])
		}
	case map[string]any:
		needsRename := false
		for key := range v {
			if redactAndPrint(ws, added, key, "\t") != key {
				needsRename = true
				break
			}
		}
		if !needsRename {
			for key, x := range v {
				v[key] = maskValue(ws, added, x)
			}
			return v
		}
		out := make(map[string]any, len(v))
		for key, x := range v {
			out[redactAndPrint(ws, added, key, "\t")] = maskValue(ws, added, x)
		}
		return out
	}
	return v
}

// error turns err into what a client gets, a *protocol.DeployError.
func (m *mask) error(err error) error {
	if err == nil {
		return nil
	}
	return m.wire(err)
}

func (m *mask) wire(err error) *protocol.DeployError {
	if known, ok := errors.AsType[*protocol.DeployError](err); ok {
		return known
	}
	code := protocol.DeployErrFailed
	for _, sentinel := range []struct {
		err  error
		code string
	}{
		{deployer.ErrStale, protocol.DeployErrStale},
		{deployer.ErrAdoptable, protocol.DeployErrAdoptable}, // is an ErrNotOwned as well
		{deployer.ErrNotOwned, protocol.DeployErrNotOwned},
		{deployer.ErrUnhealthy, protocol.DeployErrUnhealthy},
		{deployer.ErrReleaseCommand, protocol.DeployErrCommand},
		{deployer.ErrPending, protocol.DeployErrPending},
		{deployer.ErrPlanUsed, protocol.DeployErrPlanUsed},
		{deployer.ErrNoRelease, protocol.DeployErrNoRelease},
		{context.Canceled, protocol.DeployErrCanceled},
	} {
		if errors.Is(err, sentinel.err) {
			code = sentinel.code
			break
		}
	}
	text := err.Error()
	if key, ok := errors.AsType[*dockerhost.HostKeyError](err); ok && !key.Known {
		text += fmt.Sprintf("\nIf that is the fingerprint of your server, add this to the dockerhost settings of the target:\n  hostKey: %q", key.Key)
	}
	return &protocol.DeployError{Code: code, Message: m.text(text, "\n\t")}
}

func keepByte(c byte, keep string) bool {
	for i := 0; i < len(keep); i++ {
		if keep[i] == c {
			return true
		}
	}
	return false
}

func printable(s, keep string) string {
	// Fast scan: check if s is already completely printable without allocating.
	// 8-byte SWAR scan skips contiguous printable ASCII [0x20..0x7e] runs.
	n := len(s)
	firstBad := -1
	i := 0
	if n >= 8 {
		b := unsafe.Slice(unsafe.StringData(s), n)
		for i < n {
			for i+8 <= n {
				w := binary.LittleEndian.Uint64(b[i : i+8])
				// Reject any byte < 0x20, >= 0x80, or == 0x7f.
				if (w|(w-swarSpace))&swarHigh != 0 {
					break
				}
				xd := w ^ swarDEL
				if (xd-swarOnes)&^xd&swarHigh != 0 {
					break
				}
				i += 8
			}
			// Inspect the triggering 8-byte chunk (or tail) without re-running SWAR on every byte.
			limit := min(i+8, n)
			for i < limit {
				c := s[i]
				if c < utf8.RuneSelf {
					if (c >= 0x20 && c <= 0x7e) || keepByte(c, keep) {
						i++
						continue
					}
					firstBad = i
					goto foundBad
				}
				r, size := utf8.DecodeRuneInString(s[i:])
				if !unicode.IsGraphic(r) && !strings.ContainsRune(keep, r) {
					firstBad = i
					goto foundBad
				}
				i += size
			}
		}
	} else {
		for i < n {
			c := s[i]
			if c < utf8.RuneSelf {
				if (c >= 0x20 && c <= 0x7e) || keepByte(c, keep) {
					i++
					continue
				}
				firstBad = i
				break
			}
			r, size := utf8.DecodeRuneInString(s[i:])
			if !unicode.IsGraphic(r) && !strings.ContainsRune(keep, r) {
				firstBad = i
				break
			}
			i += size
		}
	}
foundBad:
	if firstBad < 0 {
		return s
	}

	var b strings.Builder
	b.Grow(len(s) + 16)
	b.WriteString(s[:firstBad])
	var qbuf [16]byte
	cleanStart := firstBad
	for i := firstBad; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if (c >= 0x20 && c <= 0x7e) || keepByte(c, keep) {
				i++
				continue
			}
			if i > cleanStart {
				b.WriteString(s[cleanStart:i])
			}
			q := strconv.AppendQuoteRune(qbuf[:0], rune(c))
			b.Write(q[1 : len(q)-1])
			i++
			cleanStart = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsGraphic(r) && !strings.ContainsRune(keep, r) {
			if i > cleanStart {
				b.WriteString(s[cleanStart:i])
			}
			q := strconv.AppendQuoteRune(qbuf[:0], r)
			b.Write(q[1 : len(q)-1])
			i += size
			cleanStart = i
			continue
		}
		i += size
	}
	if cleanStart < len(s) {
		b.WriteString(s[cleanStart:])
	}
	return b.String()
}
