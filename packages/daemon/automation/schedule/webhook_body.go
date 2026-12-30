//go:build !js

package schedule

import (
	"bytes"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// webhookBodyLimit is how much of a whole request body reaches a prompt, in bytes.
	webhookBodyLimit = 16000
	// webhookBodyFieldLimit is how much of one field of the body does.
	webhookBodyFieldLimit = 2000
	// webhookBodyFields is how many different placeholders of one prompt are filled.
	webhookBodyFields = 32

	maxWebhookPromptCache = 1024
)

// webhookPlaceholder matches {{payload}} and {{payload.some.field}} in a schedule's prompt; items of a list are named by their index, as in commits.0.message or commits[0].message.
var webhookPlaceholder = regexp.MustCompile(`\{\{\s*payload((?:\.[\pL\pN_-]+|\[\d+\])*)\s*\}\}`)

type bodyPathNode struct {
	key      string
	idx      int // >= 0 when key parses as a non-negative array index
	pathIdx  int // index into compiledWebhookPrompt.unique, or -1
	children []bodyPathNode
}

type compiledWebhookPrompt struct {
	literals  []string
	paths     []string
	unique    []string
	needWhole bool
	trie      bodyPathNode
}

type webhookBodyEncodeScratch struct {
	buf bytes.Buffer
	enc jsontext.Encoder
}

var (
	webhookPromptCacheMu sync.RWMutex
	webhookPromptCache   = make(map[string]*compiledWebhookPrompt, 32)

	webhookBodyEncOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsontext.EscapeForHTML(false),
		jsontext.WithIndent("  "),
	)
	webhookBodyEncPool = sync.Pool{
		New: func() any {
			pe := &webhookBodyEncodeScratch{}
			pe.buf.Grow(512)
			return pe
		},
	}
)

func getCompiledWebhookPrompt(prompt string) *compiledWebhookPrompt {
	if !strings.Contains(prompt, "{{") {
		return nil
	}
	webhookPromptCacheMu.RLock()
	cp, ok := webhookPromptCache[prompt]
	webhookPromptCacheMu.RUnlock()
	if ok {
		return cp
	}
	locs := webhookPlaceholder.FindAllStringSubmatchIndex(prompt, -1)
	if len(locs) == 0 {
		cp = nil
	} else {
		cp = &compiledWebhookPrompt{
			literals: make([]string, 0, len(locs)+1),
			paths:    make([]string, 0, len(locs)),
			unique:   make([]string, 0, min(len(locs), webhookBodyFields)),
			trie:     bodyPathNode{idx: -1, pathIdx: -1},
		}
		seen := make(map[string]struct{}, min(len(locs), webhookBodyFields))
		last := 0
		for _, loc := range locs {
			cp.literals = append(cp.literals, prompt[last:loc[0]])
			p := bodyPath(prompt[loc[2]:loc[3]])
			cp.paths = append(cp.paths, p)
			if _, dup := seen[p]; !dup && len(cp.unique) < webhookBodyFields {
				seen[p] = struct{}{}
				uIdx := len(cp.unique)
				cp.unique = append(cp.unique, p)
				if p == "" {
					cp.needWhole = true
					cp.trie.pathIdx = uIdx
				} else {
					insertBodyPathNode(&cp.trie, p, uIdx)
				}
			}
			last = loc[1]
		}
		cp.literals = append(cp.literals, prompt[last:])
	}
	webhookPromptCacheMu.Lock()
	if len(webhookPromptCache) >= maxWebhookPromptCache {
		clear(webhookPromptCache)
	}
	webhookPromptCache[prompt] = cp
	webhookPromptCacheMu.Unlock()
	return cp
}

// WebhookBody is the request body a sender means: GitHub sends its JSON as the only field of a form unless the hook is set to JSON.
func WebhookBody(h http.Header, body []byte) []byte {
	const formType = "application/x-www-form-urlencoded"
	ct := strings.TrimSpace(headerGetCanonical(h, "Content-Type"))
	if len(ct) < len(formType) || !strings.EqualFold(ct[:len(formType)], formType) {
		return body
	}
	if len(ct) > len(formType) {
		if kind, _, err := mime.ParseMediaType(ct); err != nil || kind != formType {
			return body
		}
	}
	form, err := url.ParseQuery(string(body))
	if err != nil || len(form) != 1 || !gjson.Valid(form.Get("payload")) {
		return body
	}
	return []byte(form.Get("payload"))
}

func insertBodyPathNode(root *bodyPathNode, path string, pathIdx int) {
	cur := root
	for rest := path; ; {
		key, next, more := strings.Cut(rest, ".")
		childIdx := -1
		for i := range cur.children {
			if cur.children[i].key == key {
				childIdx = i
				break
			}
		}
		if childIdx < 0 {
			idx := -1
			if n, err := strconv.Atoi(key); err == nil && n >= 0 {
				idx = n
			}
			cur.children = append(cur.children, bodyPathNode{key: key, idx: idx, pathIdx: -1})
			childIdx = len(cur.children) - 1
		}
		cur = &cur.children[childIdx]
		if !more {
			cur.pathIdx = pathIdx
			return
		}
		rest = next
	}
}

// collectBodyTrie walks root once per object/array level, recording the last-seen gjson.Result for each requested path.
func collectBodyTrie(cur gjson.Result, node *bodyPathNode, results []gjson.Result) {
	if node.pathIdx >= 0 {
		results[node.pathIdx] = cur
	}
	if len(node.children) == 0 {
		return
	}
	if cur.IsObject() {
		if len(node.children) == 1 {
			child := &node.children[0]
			var found gjson.Result
			cur.ForEach(func(k, v gjson.Result) bool {
				if k.Str == child.key {
					found = v
				}
				return true
			})
			if found.Exists() {
				collectBodyTrie(found, child, results)
			}
			return
		}
		// Keep last value per child key (matching encoding/json duplicate-key semantics) before descending.
		var matchedBuf [8]gjson.Result
		var matched []gjson.Result
		if len(node.children) <= len(matchedBuf) {
			matched = matchedBuf[:len(node.children)]
		} else {
			matched = make([]gjson.Result, len(node.children))
		}
		cur.ForEach(func(k, v gjson.Result) bool {
			ks := k.Str
			for i := range node.children {
				if node.children[i].key == ks {
					matched[i] = v
					break
				}
			}
			return true
		})
		for i := range node.children {
			if matched[i].Exists() {
				collectBodyTrie(matched[i], &node.children[i], results)
			}
		}
		return
	}
	if cur.IsArray() {
		maxIdx := -1
		for i := range node.children {
			if node.children[i].idx > maxIdx {
				maxIdx = node.children[i].idx
			}
		}
		if maxIdx < 0 {
			return
		}
		pos := 0
		cur.ForEach(func(_, v gjson.Result) bool {
			for i := range node.children {
				if node.children[i].idx == pos {
					collectBodyTrie(v, &node.children[i], results)
				}
			}
			pos++
			return pos <= maxIdx
		})
	}
}

// webhookBodyValues reads from a request body what the placeholders of a prompt ask for. A prompt without one keeps nothing of the body.
func webhookBodyValues(prompt string, body []byte) map[string]string {
	cp := getCompiledWebhookPrompt(prompt)
	if cp == nil {
		return nil
	}
	values := make(map[string]string, len(cp.unique))
	if !gjson.ValidBytes(body) {
		raw := string(body)
		for _, path := range cp.unique {
			if path == "" {
				values[""] = cleanBodyText(raw, webhookBodyLimit)
			} else {
				values[path] = ""
			}
		}
		return values
	}
	root := gjson.ParseBytes(body)
	var resBuf [webhookBodyFields]gjson.Result
	results := resBuf[:len(cp.unique)]
	collectBodyTrie(root, &cp.trie, results)
	for i, path := range cp.unique {
		limit := webhookBodyFieldLimit
		if path == "" {
			limit = webhookBodyLimit
		}
		values[path] = cleanBodyText(gjsonBodyText(results[i]), limit)
	}
	return values
}

// bodyPath is one spelling for the paths of a placeholder: "commits.0.message".
func bodyPath(path string) string {
	if strings.IndexByte(path, '[') < 0 && strings.IndexByte(path, ']') < 0 {
		return strings.TrimPrefix(path, ".")
	}
	var b strings.Builder
	b.Grow(len(path))
	for i := 0; i < len(path); i++ {
		switch c := path[i]; c {
		case '[':
			if b.Len() > 0 {
				b.WriteByte('.')
			}
		case ']':
		default:
			if b.Len() == 0 && c == '.' {
				continue
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}

func gjsonBodyText(r gjson.Result) string {
	switch r.Type {
	case gjson.Null:
		return ""
	case gjson.String:
		return r.Str
	case gjson.Number:
		return r.Raw
	case gjson.True:
		return "true"
	case gjson.False:
		return "false"
	case gjson.JSON:
		dec := jsonv1.NewDecoder(strings.NewReader(r.Raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return ""
		}
		pe := webhookBodyEncPool.Get().(*webhookBodyEncodeScratch)
		pe.buf.Reset()
		pe.enc.Reset(&pe.buf, webhookBodyEncOpts)
		err := jsonv2.MarshalEncode(&pe.enc, v)
		var out string
		if err == nil {
			out = pe.buf.String()
		}
		if pe.buf.Cap() <= 64<<10 {
			webhookBodyEncPool.Put(pe)
		}
		return out
	default:
		return ""
	}
}

// cleanBodyText makes text of a request body safe to put into a prompt: no control characters apart from line breaks and tabs, credentials redacted, at most limit bytes.
func cleanBodyText(s string, limit int) string {
	needsMap := false
	hasNonASCII := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			hasNonASCII = true
			needsMap = true
			break
		}
		if c < 0x20 && c != '\n' && c != '\t' || c == 0x7f {
			needsMap = true
		}
	}
	if needsMap {
		if hasNonASCII {
			s = strings.Map(func(r rune) rune {
				switch {
				case r == '\n' || r == '\t':
					return r
				case r == '\r':
					return -1
				case unicode.IsControl(r) || r == '\u2028' || r == '\u2029':
					return ' '
				}
				return r
			}, strings.ToValidUTF8(s, "\uFFFD"))
		} else {
			var b strings.Builder
			b.Grow(len(s))
			for i := 0; i < len(s); i++ {
				c := s[i]
				switch {
				case c == '\r':
				case c == '\n' || c == '\t' || (c >= 0x20 && c < 0x7f):
					b.WriteByte(c)
				default:
					b.WriteByte(' ')
				}
			}
			s = b.String()
		}
	}
	if mayContainCredential(s) {
		s = credentialValue.ReplaceAllString(s, "[redacted]")
	}
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n… (" + strconv.Itoa(len(s)-cut) + " more bytes)"
}

// fillPayload puts the values of a run's event where the prompt asks for them, each inside the event's tag. A run without a webhook event, by hand or by the clock, says that there is none.
func fillPayload(prompt string, trigger *protocol.ScheduleRunTrigger, tag string) string {
	cp := getCompiledWebhookPrompt(prompt)
	if cp == nil {
		return prompt
	}
	var b strings.Builder
	b.Grow(len(prompt) + len(cp.paths)*(len(tag)*2+16))
	for i, path := range cp.paths {
		b.WriteString(cp.literals[i])
		if trigger == nil || trigger.Source != protocol.ScheduleTriggerWebhook {
			b.WriteString("(no payload: a webhook did not start this run)")
		} else {
			value := trigger.Payload[path]
			if value == "" {
				b.WriteString("(not in the payload)")
			} else {
				b.WriteByte('<')
				b.WriteString(tag)
				b.WriteByte('>')
				if strings.IndexByte(value, '\n') >= 0 {
					b.WriteByte('\n')
					b.WriteString(value)
					b.WriteByte('\n')
				} else {
					b.WriteString(value)
				}
				b.WriteString("</")
				b.WriteString(tag)
				b.WriteByte('>')
			}
		}
	}
	b.WriteString(cp.literals[len(cp.paths)])
	return b.String()
}
