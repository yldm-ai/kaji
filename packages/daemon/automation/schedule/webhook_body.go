//go:build !js

package schedule

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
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

type compiledWebhookPrompt struct {
	literals  []string
	paths     []string
	unique    []string
	needWhole bool
	topKeys   map[string]struct{}
}

type webhookBodyDecodeScratch struct {
	br  bytes.Reader
	dec jsontext.Decoder
}

type webhookBodyEncodeScratch struct {
	buf bytes.Buffer
	enc jsontext.Encoder
}

var (
	webhookPromptCacheMu sync.RWMutex
	webhookPromptCache   = make(map[string]*compiledWebhookPrompt, 32)

	webhookBodyDecOpts = jsonv2.JoinOptions(
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	webhookBodyEncOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsontext.EscapeForHTML(false),
		jsontext.WithIndent("  "),
	)
	webhookBodyDecPool = sync.Pool{
		New: func() any {
			return &webhookBodyDecodeScratch{}
		},
	}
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
		}
		seen := make(map[string]struct{}, min(len(locs), webhookBodyFields))
		last := 0
		for _, loc := range locs {
			cp.literals = append(cp.literals, prompt[last:loc[0]])
			p := bodyPath(prompt[loc[2]:loc[3]])
			cp.paths = append(cp.paths, p)
			if _, dup := seen[p]; !dup && len(cp.unique) < webhookBodyFields {
				seen[p] = struct{}{}
				cp.unique = append(cp.unique, p)
				if p == "" {
					cp.needWhole = true
				} else {
					top, _, _ := strings.Cut(p, ".")
					if cp.topKeys == nil {
						cp.topKeys = make(map[string]struct{}, 8)
					}
					cp.topKeys[top] = struct{}{}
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

func decodeWebhookJSON(dec *jsontext.Decoder, topFilter map[string]struct{}, depth int) (any, error) {
	if depth > 256 {
		return nil, errors.New("json nesting too deep")
	}
	switch dec.PeekKind() {
	case '{':
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		m := make(map[string]any)
		for dec.PeekKind() != '}' {
			kTok, err := dec.ReadToken()
			if err != nil {
				return nil, err
			}
			key := kTok.String()
			if topFilter != nil {
				if _, want := topFilter[key]; !want {
					if err := dec.SkipValue(); err != nil {
						return nil, err
					}
					continue
				}
			}
			v, err := decodeWebhookJSON(dec, nil, depth+1)
			if err != nil {
				return nil, err
			}
			m[key] = v
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return m, nil
	case '[':
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		arr := make([]any, 0)
		for dec.PeekKind() != ']' {
			v, err := decodeWebhookJSON(dec, nil, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return arr, nil
	case '"':
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		return tok.String(), nil
	case '0':
		raw, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		return json.Number(raw), nil
	case 't', 'f':
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		return tok.Bool(), nil
	case 'n':
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return nil, nil
	default:
		_, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("unexpected json token")
	}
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
	if err != nil || len(form) != 1 || !json.Valid([]byte(form.Get("payload"))) {
		return body
	}
	return []byte(form.Get("payload"))
}

// webhookBodyValues reads from a request body what the placeholders of a prompt ask for. A prompt without one keeps nothing of the body.
func webhookBodyValues(prompt string, body []byte) map[string]string {
	cp := getCompiledWebhookPrompt(prompt)
	if cp == nil {
		return nil
	}
	// Strings have to be decoded before cleanBodyText sees them: it does not know a credential in which a character is escaped.
	var doc any
	sc := webhookBodyDecPool.Get().(*webhookBodyDecodeScratch)
	sc.br.Reset(body)
	sc.dec.Reset(&sc.br, webhookBodyDecOpts)
	var topFilter map[string]struct{}
	if !cp.needWhole {
		topFilter = cp.topKeys
	}
	parsed, err := decodeWebhookJSON(&sc.dec, topFilter, 0)
	if err == nil {
		if _, eofErr := sc.dec.ReadToken(); !errors.Is(eofErr, io.EOF) {
			err = errors.New("trailing json tokens")
		}
	}
	webhookBodyDecPool.Put(sc)
	if err != nil {
		doc = string(body)
	} else {
		doc = parsed
	}
	values := make(map[string]string, len(cp.unique))
	for _, path := range cp.unique {
		limit := webhookBodyFieldLimit
		if path == "" {
			limit = webhookBodyLimit
		}
		values[path] = cleanBodyText(bodyText(bodyField(doc, path)), limit)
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

func bodyField(doc any, path string) any {
	if path == "" {
		return doc
	}
	for rest := path; ; {
		key, next, more := strings.Cut(rest, ".")
		switch v := doc.(type) {
		case map[string]any:
			doc = v[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) {
				return nil
			}
			doc = v[i]
		default:
			return nil
		}
		if !more {
			return doc
		}
		rest = next
	}
}

func bodyText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case json.Number:
		return string(v)
	case bool:
		if v {
			return "true"
		}
		return "false"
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
