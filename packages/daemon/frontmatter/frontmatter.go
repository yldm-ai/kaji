// Package frontmatter reads the YAML front matter that opens Markdown files such as SKILL.md skills and slash command files.
package frontmatter

import (
	"bytes"
	"errors"
	"fmt"
	"hash/maphash"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	// clipRunes caps a one-line description.
	clipRunes = 120

	frontCacheSlots     = 256
	maxCachedFrontBytes = 16 << 10
)

type frontCacheEntry struct {
	hash    uint64
	raw     []byte
	entries []Field
	err     error
}

var (
	utf8BOM       = []byte("\uFEFF")
	frontHashSeed = maphash.MakeSeed()
	frontCache    [frontCacheSlots]atomic.Pointer[frontCacheEntry]
	quoteBufPool  = sync.Pool{
		New: func() any {
			b := new(bytes.Buffer)
			b.Grow(512)
			return b
		},
	}
)

func isOpenDelim(line []byte) bool {
	s, e := 0, len(line)
	for s < e && (line[s] == ' ' || line[s] == '\t' || line[s] == '\r') {
		s++
	}
	for e > s && (line[e-1] == ' ' || line[e-1] == '\t' || line[e-1] == '\r') {
		e--
	}
	return e-s == 3 && line[s] == '-' && line[s+1] == '-' && line[s+2] == '-'
}

func isCloseDelim(line []byte) bool {
	e := len(line)
	for e > 0 && (line[e-1] == ' ' || line[e-1] == '\t' || line[e-1] == '\r') {
		e--
	}
	if e != 3 {
		return false
	}
	return (line[0] == '-' && line[1] == '-' && line[2] == '-') ||
		(line[0] == '.' && line[1] == '.' && line[2] == '.')
}

// Split separates a leading `---` delimited YAML block from the Markdown body. ok is false, and body is the whole content, when the content does not open with a closed front matter block.
func Split(content []byte) (front, body []byte, ok bool) {
	content = bytes.TrimPrefix(content, utf8BOM)
	nl := bytes.IndexByte(content, '\n')
	if nl < 0 || !isOpenDelim(content[:nl]) {
		return nil, content, false
	}
	rest := content[nl+1:]
	for off := 0; off <= len(rest); {
		rel := bytes.IndexByte(rest[off:], '\n')
		var line []byte
		more := rel >= 0
		if more {
			line = rest[off : off+rel]
		} else {
			line = rest[off:]
		}
		if isCloseDelim(line) {
			end := off + len(line)
			if more {
				end++
			}
			return rest[:off], rest[end:], true
		}
		if !more {
			break
		}
		off += len(line) + 1
	}
	return nil, content, false
}

// Fields decodes the front matter into a map from each top-level key to its text: scalars (including block scalars and quoted strings) give their value, and sequences or mappings give their flow-style YAML. A file without front matter yields an empty map; the body is returned either way.
func Fields(content []byte) (map[string]string, []byte, error) {
	front, body, ok := Split(content)
	if !ok {
		return map[string]string{}, body, nil
	}
	if len(front) <= maxCachedFrontBytes {
		h := maphash.Bytes(frontHashSeed, front)
		slot := h & (frontCacheSlots - 1)
		if cached := frontCache[slot].Load(); cached != nil && cached.hash == h && bytes.Equal(cached.raw, front) {
			if cached.err != nil {
				return map[string]string{}, body, cached.err
			}
			out := make(map[string]string, len(cached.entries))
			for _, f := range cached.entries {
				out[f.Name] = f.Value
			}
			return out, body, nil
		}
		entries, err := parseFieldsYAML(front)
		frontCache[slot].Store(&frontCacheEntry{
			hash:    h,
			raw:     bytes.Clone(front),
			entries: entries,
			err:     err,
		})
		if err != nil {
			return map[string]string{}, body, err
		}
		out := make(map[string]string, len(entries))
		for _, f := range entries {
			out[f.Name] = f.Value
		}
		return out, body, nil
	}
	entries, err := parseFieldsYAML(front)
	if err != nil {
		return map[string]string{}, body, err
	}
	out := make(map[string]string, len(entries))
	for _, f := range entries {
		out[f.Name] = f.Value
	}
	return out, body, nil
}

func parseFieldsYAML(front []byte) ([]Field, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(front, &doc); err != nil {
		// Claude Code command files commonly carry unquoted values that are not valid YAML, such as `argument-hint: [pr-number] [priority]`; quote such values and parse once more before giving up.
		doc = yaml.Node{}
		if retryErr := yaml.Unmarshal(quoteInvalidValues(front), &doc); retryErr != nil {
			return nil, err
		}
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return nil, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("front matter must be a YAML mapping")
	}
	pairs := root.Content
	entries := make([]Field, 0, len(pairs)/2)
	seen := make(map[string]struct{}, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i].Tag == "!!merge" {
			var nodes map[string]yaml.Node
			if err := yaml.Unmarshal(front, &nodes); err != nil {
				if retryErr := yaml.Unmarshal(quoteInvalidValues(front), &nodes); retryErr != nil {
					return nil, err
				}
			}
			merged := make([]Field, 0, len(nodes))
			for key, node := range nodes {
				merged = append(merged, Field{Name: key, Value: nodeText(&node)})
			}
			return merged, nil
		}
		key := pairs[i].Value
		if pairs[i].Kind != yaml.ScalarNode {
			key = nodeText(pairs[i])
		}
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("front matter: duplicate key %q", key)
		}
		seen[key] = struct{}{}
		entries = append(entries, Field{Name: key, Value: nodeText(pairs[i+1])})
	}
	return entries, nil
}

// Field is one top-level key of front matter with its text.
type Field struct{ Name, Value string }

// Ordered decodes the YAML of a front matter block, without its delimiters, into its top-level keys in the order they are written, with the texts Fields gives. ok is false when it is not a mapping that can be read.
func Ordered(front []byte) (fields []Field, ok bool) {
	var doc yaml.Node
	if err := yaml.Unmarshal(front, &doc); err != nil {
		doc = yaml.Node{}
		if err := yaml.Unmarshal(quoteInvalidValues(front), &doc); err != nil {
			return nil, false
		}
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false
	}
	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		fields = append(fields, Field{Name: nodeText(pairs[i]), Value: nodeText(pairs[i+1])})
	}
	return fields, true
}

// Lead returns the first non-empty, non-heading line of a Markdown body, clipped like Clip, as a fallback description.
func Lead(body []byte) string {
	rest := body
	for len(rest) > 0 {
		var line []byte
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = nil
		}
		// Fast ASCII trim before falling back to Unicode bytes.TrimSpace if needed.
		s, e := 0, len(line)
		for s < e && (line[s] == ' ' || line[s] == '\t' || line[s] == '\r') {
			s++
		}
		for e > s && (line[e-1] == ' ' || line[e-1] == '\t' || line[e-1] == '\r') {
			e--
		}
		t := line[s:e]
		if len(t) > 0 && (t[0] >= utf8.RuneSelf || t[len(t)-1] >= utf8.RuneSelf) {
			t = bytes.TrimSpace(t)
		}
		if len(t) > 0 && t[0] != '#' {
			return clipBytes(t)
		}
	}
	return ""
}

func clipBytes(b []byte) string {
	if len(b) <= clipRunes {
		return string(b)
	}
	// Fast ASCII prefix check.
	ascii := true
	for i := 0; i < clipRunes; i++ {
		if b[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		var sb strings.Builder
		sb.Grow(clipRunes + len("…"))
		sb.Write(b[:clipRunes])
		sb.WriteString("…")
		return sb.String()
	}
	n := 0
	for i := 0; i < len(b); {
		if n == clipRunes {
			var sb strings.Builder
			sb.Grow(i + len("…"))
			sb.Write(b[:i])
			sb.WriteString("…")
			return sb.String()
		}
		if b[i] < utf8.RuneSelf {
			i++
		} else {
			_, w := utf8.DecodeRune(b[i:])
			i += w
		}
		n++
	}
	return string(b)
}

// Clip shortens a one-line description to 120 runes plus an ellipsis.
func Clip(s string) string {
	if len(s) <= clipRunes {
		return s
	}
	ascii := true
	i := 0
	for ; i+8 <= clipRunes; i += 8 {
		if (s[i] | s[i+1] | s[i+2] | s[i+3] | s[i+4] | s[i+5] | s[i+6] | s[i+7]) >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		for ; i < clipRunes; i++ {
			if s[i] >= utf8.RuneSelf {
				ascii = false
				break
			}
		}
	}
	if ascii {
		return s[:clipRunes] + "…"
	}
	n := 0
	for idx := range s {
		if n == clipRunes {
			return s[:idx] + "…"
		}
		n++
	}
	return s
}

func nodeText(node *yaml.Node) string {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			return ""
		}
		return strings.TrimSpace(node.Value)
	case yaml.AliasNode:
		if node.Alias != nil {
			return nodeText(node.Alias)
		}
		return ""
	default:
		flow := *node
		flow.Style |= yaml.FlowStyle
		b, err := yaml.Marshal(&flow)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
}

// mayBeInvalidYAMLValue quickly reports whether value contains any character
// that could make `key: value` invalid YAML when unquoted.
func mayBeInvalidYAMLValue(v []byte) bool {
	if len(v) == 0 {
		return false
	}
	switch v[0] {
	case '\'', '"', '[', '{', '*', '&', '!', '%', '@', '`', '?', '|', '>', ',', ':', '-':
		return true
	}
	if v[len(v)-1] == ':' {
		return true
	}
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case ':', '[', ']', '{', '}', '#', ',', '\'', '"':
			return true
		}
	}
	return false
}

// readable puts U+FFFD in place of the bytes that are no UTF-8, as in a file saved in an old encoding, and of control characters, neither of which YAML takes. Agents read such a file the same way. A NUL stays, as they refuse it too.
func readable(front []byte) []byte {
	return bytes.Map(func(r rune) rune {
		if unicode.IsControl(r) && !strings.ContainsRune("\x00\t\n\r\u0085", r) {
			return utf8.RuneError
		}
		return r
	}, front)
}

// quoteInvalidValues makes front readable and single-quotes the value of every top-level `key: value` line that is not valid YAML on its own, leaving indented lines (nested keys, block scalar content) untouched.
func quoteInvalidValues(front []byte) []byte {
	b := quoteBufPool.Get().(*bytes.Buffer)
	b.Reset()
	if b.Cap() < len(front)+32 {
		b.Grow(len(front) + 32)
	}
	rest := readable(front)
	var probe yaml.Node
	for len(rest) > 0 {
		var line []byte
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = nil
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		key, rawVal, ok := bytes.Cut(line, []byte{':'})
		value := bytes.TrimSpace(rawVal)
		if ok && len(key) > 0 && len(bytes.TrimSpace(key)) == len(key) && key[0] != '#' && len(value) > 0 && mayBeInvalidYAMLValue(value) {
			probe = yaml.Node{}
			if yaml.Unmarshal(line, &probe) != nil {
				b.Write(key)
				b.WriteString(": '")
				for _, ch := range value {
					if ch == '\'' {
						b.WriteString("''")
					} else {
						b.WriteByte(ch)
					}
				}
				b.WriteString("'\n")
				continue
			}
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	out := bytes.Clone(b.Bytes())
	if b.Cap() <= 64<<10 {
		quoteBufPool.Put(b)
	}
	return out
}
