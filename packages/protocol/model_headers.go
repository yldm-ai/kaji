package protocol

import (
	"bufio"
	"errors"
	"maps"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
)

// KeptHeaderValue stands for the saved value of a header where a client, which never gets the values, edits the headers.
const KeptHeaderValue = "••••••"

// ParseHeaderLines reads HTTP headers written as one "Name: value" a line. Its error does not repeat a line, which may hold a credential.
func ParseHeaderLines(text string) (map[string]string, error) {
	var b strings.Builder
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			b.WriteString(line + "\r\n")
		}
	}
	if b.Len() == 0 {
		return nil, nil
	}
	b.WriteString("\r\n")
	parsed, err := textproto.NewReader(bufio.NewReader(strings.NewReader(b.String()))).ReadMIMEHeader()
	if err != nil {
		return nil, errors.New("write each request header on a line of its own, as Name: value")
	}
	out := make(map[string]string, len(parsed))
	for name, values := range parsed {
		out[name] = strings.Join(values, ", ")
	}
	return out, nil
}

// HeaderLines is the opposite of ParseHeaderLines.
func HeaderLines(headers map[string]string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		b.WriteString(name + ": " + headers[name] + "\n")
	}
	return b.String()
}

// KeptHeaderLines are the headers with these names, all with their saved values.
func KeptHeaderLines(names []string) string {
	headers := make(map[string]string, len(names))
	for _, name := range names {
		headers[name] = KeptHeaderValue
	}
	return HeaderLines(headers)
}

// KeepHeaderValues puts the values of saved in the place of each KeptHeaderValue in text. A header that was not saved goes away with it.
func KeepHeaderValues(text, saved string) string {
	if !strings.Contains(text, KeptHeaderValue) {
		return text
	}
	headers, err := ParseHeaderLines(text)
	if err != nil {
		return text
	}
	old, _ := ParseHeaderLines(saved)
	for name, value := range headers {
		if value != KeptHeaderValue {
			continue
		}
		if headers[name] = old[name]; headers[name] == "" {
			delete(headers, name)
		}
	}
	return HeaderLines(headers)
}

// KajiAgentServiceOrigin is where Kaji's own agent sends its key and headers with these options.
func KajiAgentServiceOrigin(options map[string]any) string {
	option := func(name string) string {
		value, _ := options[name].(string)
		return strings.TrimSpace(value)
	}
	raw := option(KajiAgentOptionBaseURL)
	if raw == "" {
		if option(KajiAgentOptionAPI) == KajiAgentAPIAnthropic {
			return "https://api.anthropic.com"
		}
		return "https://api.openai.com"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}
