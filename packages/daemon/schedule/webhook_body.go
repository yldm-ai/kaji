//go:build !js

package schedule

import (
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/go-json-experiment/json/jsontext"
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
)

// webhookPlaceholder matches {{payload}} and {{payload.some.field}} in a schedule's prompt; items of a list are named by their index, as in commits.0.message or commits[0].message.
var webhookPlaceholder = regexp.MustCompile(`\{\{\s*payload((?:\.[\pL\pN_-]+|\[\d+\])*)\s*\}\}`)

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
	if err != nil || len(form) != 1 {
		return body
	}
	payload := form.Get("payload")
	if !gjson.Valid(payload) {
		return body
	}
	return []byte(payload)
}

// webhookBodyValues reads from a request body what the placeholders of a prompt ask for. A prompt without one keeps nothing of the body.
func webhookBodyValues(prompt string, body []byte) map[string]string {
	if !strings.Contains(prompt, "{{") {
		return nil
	}
	asked := webhookPlaceholder.FindAllStringSubmatchIndex(prompt, -1)
	if len(asked) == 0 {
		return nil
	}
	isJSON := gjson.ValidBytes(body)
	var root gjson.Result
	if isJSON {
		root = gjson.Parse(unsafe.String(unsafe.SliceData(body), len(body)))
	}
	values := make(map[string]string, min(len(asked), webhookBodyFields))
	for _, loc := range asked {
		path := bodyPath(prompt[loc[2]:loc[3]])
		if _, done := values[path]; done || len(values) == webhookBodyFields {
			continue
		}
		limit := webhookBodyFieldLimit
		if path == "" {
			limit = webhookBodyLimit
		}
		var text string
		if !isJSON {
			if path == "" {
				text = string(body)
			}
		} else if path == "" {
			text = gjsonBodyText(root)
		} else {
			text = gjsonBodyText(root.Get(path))
		}
		values[path] = cleanBodyText(text, limit)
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
		return strings.Clone(r.Str)
	case gjson.Number:
		return strings.Clone(r.Raw)
	case gjson.True:
		return "true"
	case gjson.False:
		return "false"
	case gjson.JSON:
		v := jsontext.Value(append([]byte(nil), r.Raw...))
		if v.Indent(jsontext.WithIndent("  ")) != nil {
			return ""
		}
		return string(v)
	}
	return ""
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
	if !strings.Contains(prompt, "{{") {
		return prompt
	}
	locs := webhookPlaceholder.FindAllStringSubmatchIndex(prompt, -1)
	if len(locs) == 0 {
		return prompt
	}
	var b strings.Builder
	b.Grow(len(prompt) + len(locs)*(len(tag)*2+16))
	last := 0
	for _, loc := range locs {
		b.WriteString(prompt[last:loc[0]])
		if trigger == nil || trigger.Source != protocol.ScheduleTriggerWebhook {
			b.WriteString("(no payload: a webhook did not start this run)")
		} else {
			path := bodyPath(prompt[loc[2]:loc[3]])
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
		last = loc[1]
	}
	b.WriteString(prompt[last:])
	return b.String()
}
