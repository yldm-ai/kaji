//go:build !js

package schedule

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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
	if kind, _, err := mime.ParseMediaType(h.Get("Content-Type")); err != nil || kind != "application/x-www-form-urlencoded" {
		return body
	}
	form, err := url.ParseQuery(string(body))
	if err != nil || len(form) != 1 || !json.Valid([]byte(form.Get("payload"))) {
		return body
	}
	return []byte(form.Get("payload"))
}

// webhookBodyValues reads from a request body what the placeholders of a prompt ask for. A prompt without one keeps nothing of the body.
func webhookBodyValues(prompt string, body []byte) map[string]string {
	asked := webhookPlaceholder.FindAllStringSubmatch(prompt, -1)
	if len(asked) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if dec.Decode(&doc) != nil || dec.More() {
		doc = string(body)
	}
	values := map[string]string{}
	for _, m := range asked {
		path := bodyPath(m[1])
		if _, done := values[path]; done || len(values) == webhookBodyFields {
			continue
		}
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
	return strings.TrimPrefix(strings.NewReplacer("[", ".", "]", "").Replace(path), ".")
}

func bodyField(doc any, path string) any {
	if path == "" {
		return doc
	}
	for _, key := range strings.Split(path, ".") {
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
	}
	return doc
}

func bodyText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if enc.Encode(v) != nil {
		return ""
	}
	return b.String()
}

// cleanBodyText makes text of a request body safe to put into a prompt: no control characters apart from line breaks and tabs, credentials redacted, at most limit bytes.
func cleanBodyText(s string, limit int) string {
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
	s = strings.TrimSpace(credentialValue.ReplaceAllString(s, "[redacted]"))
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
	return webhookPlaceholder.ReplaceAllStringFunc(prompt, func(m string) string {
		path := bodyPath(webhookPlaceholder.FindStringSubmatch(m)[1])
		if trigger == nil || trigger.Source != protocol.ScheduleTriggerWebhook {
			return "(no payload: a webhook did not start this run)"
		}
		value := trigger.Payload[path]
		if value == "" {
			return "(not in the payload)"
		}
		if strings.Contains(value, "\n") {
			value = "\n" + value + "\n"
		}
		return "<" + tag + ">" + value + "</" + tag + ">"
	})
}
