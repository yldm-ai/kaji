// Package structured asks a coding agent for a JSON reply that matches a JSON Schema, validating the reply and re-prompting with the validation errors until it conforms or the retry budget runs out.
package structured

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/google/jsonschema-go/jsonschema"
)

// DefaultMaxRetries matches Paseo's structured run: the first attempt plus two corrective re-prompts.
const DefaultMaxRetries = 2

// Caller sends one prompt to the session and returns its final assistant message.
type Caller func(ctx context.Context, prompt string) (string, error)

// ResponseError reports that the session never produced JSON matching the schema.
type ResponseError struct {
	LastResponse     string
	ValidationErrors []string
}

func (e *ResponseError) Error() string {
	return "session response did not match the required JSON schema"
}

// Schema is a parsed JSON Schema ready for validation.
type Schema struct {
	source     []byte
	resolved   *jsonschema.Resolved
	prettyOnce sync.Once
	pretty     string
}

// LoadSchema accepts either an inline JSON object or a path to a JSON schema file, mirroring `paseo run --output-schema`.
func LoadSchema(value string) (*Schema, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, errors.New("--output-schema cannot be empty")
	}
	source := []byte(trimmed)
	if !strings.HasPrefix(trimmed, "{") {
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read output schema file %s: %w", trimmed, err)
		}
		source = b
	}
	return ParseSchema(source)
}

const schemaCacheSlots = 16

var (
	schemaCacheMu   sync.RWMutex
	schemaCacheRing [schemaCacheSlots]*Schema
	schemaCacheNext int

	structuredJSONV1Opts = jsonv1.DefaultOptionsV1()
	extractJSONOpts      = jsonv2.JoinOptions(
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	extractScannerPool = sync.Pool{
		New: func() any {
			return &extractScanner{}
		},
	}
)

type extractScanner struct {
	sr  strings.Reader
	dec *jsontext.Decoder
}

// ParseSchema parses and resolves a JSON Schema document, which must be a JSON object.
func ParseSchema(source []byte) (*Schema, error) {
	if len(source) > 0 && len(source) <= 64*1024 {
		schemaCacheMu.RLock()
		for _, cached := range schemaCacheRing {
			if cached != nil && len(cached.source) == len(source) && bytes.Equal(cached.source, source) {
				schemaCacheMu.RUnlock()
				return cached, nil
			}
		}
		schemaCacheMu.RUnlock()
	}
	trimmed := bytes.TrimLeft(source, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		if !jsontext.Value(source).IsValid() {
			var dummy any
			if err := jsonv2.Unmarshal(source, &dummy, structuredJSONV1Opts); err != nil {
				return nil, fmt.Errorf("parse output schema JSON: %w", err)
			}
		}
		return nil, errors.New("output schema must be a JSON object")
	}
	var js jsonschema.Schema
	if err := jsonv2.Unmarshal(source, &js, structuredJSONV1Opts); err != nil {
		if !jsontext.Value(source).IsValid() {
			return nil, fmt.Errorf("parse output schema JSON: %w", err)
		}
		return nil, fmt.Errorf("parse output schema: %w", err)
	}
	resolved, err := js.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("resolve output schema: %w", err)
	}
	srcCopy := make([]byte, len(source))
	copy(srcCopy, source)
	out := &Schema{source: srcCopy, resolved: resolved}
	if len(srcCopy) <= 64*1024 {
		schemaCacheMu.Lock()
		schemaCacheRing[schemaCacheNext] = out
		schemaCacheNext = (schemaCacheNext + 1) % schemaCacheSlots
		schemaCacheMu.Unlock()
	}
	return out, nil
}

// Validate checks a decoded JSON value and returns human-readable errors, or nil when it conforms.
func (s *Schema) Validate(value any) []string {
	err := s.resolved.Validate(value)
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.IndexByte(msg, '\n') < 0 {
		if trimmed := strings.TrimSpace(msg); trimmed != "" {
			return []string{trimmed}
		}
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(msg, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func (s *Schema) prettyJSON() string {
	s.prettyOnce.Do(func() {
		val := jsontext.Value(slices.Clone(s.source))
		if err := val.Indent(jsontext.WithIndent("  ")); err == nil {
			s.pretty = string(val)
			return
		}
		s.pretty = string(s.source)
	})
	return s.pretty
}

// BasePrompt appends the schema instructions to the user's task.
func (s *Schema) BasePrompt(prompt string) string {
	const header = "\n\nYou must respond with JSON only that matches this JSON Schema:\n"
	trimmed := strings.TrimSpace(prompt)
	schemaText := s.prettyJSON()
	var b strings.Builder
	b.Grow(len(trimmed) + len(header) + len(schemaText))
	b.WriteString(trimmed)
	b.WriteString(header)
	b.WriteString(schemaText)
	return b.String()
}

func retryPrompt(basePrompt string, errs []string) string {
	const (
		mid    = "\n\nPrevious response was invalid with validation errors:\n"
		footer = "\n\nRespond again with JSON only that matches the schema."
	)
	var b strings.Builder
	extra := len("- Unknown validation error")
	if len(errs) > 0 {
		extra = 0
		for _, e := range errs {
			extra += len(e) + 3
		}
	}
	b.Grow(len(basePrompt) + len(mid) + extra + len(footer))
	b.WriteString(basePrompt)
	b.WriteString(mid)
	if len(errs) == 0 {
		b.WriteString("- Unknown validation error")
	} else {
		for i, e := range errs {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("- ")
			b.WriteString(e)
		}
	}
	b.WriteString(footer)
	return b.String()
}

// Generate runs the prompt/validate/re-prompt loop and returns the first conforming JSON value as the session wrote it, since decoding would round large numbers.
func Generate(ctx context.Context, caller Caller, prompt string, schema *Schema, maxRetries int) (jsontext.Value, error) {
	if maxRetries < 0 {
		maxRetries = 0
	}
	base := schema.BasePrompt(prompt)
	attempt := base
	var lastResponse string
	var lastErrs []string
	sc := extractScannerPool.Get().(*extractScanner)
	defer extractScannerPool.Put(sc)
	for i := 0; i <= maxRetries; i++ {
		resp, err := caller(ctx, attempt)
		if err != nil {
			return nil, err
		}
		lastResponse = resp
		var raw jsontext.Value
		var parsed any
		extracted := ExtractJSON(resp)
		sc.sr.Reset(extracted)
		if sc.dec == nil {
			sc.dec = jsontext.NewDecoder(&sc.sr)
		} else {
			sc.dec.Reset(&sc.sr)
		}
		val, err := sc.dec.ReadValue()
		if err == nil {
			err = jsonv2.Unmarshal(val, &parsed, structuredJSONV1Opts)
			if err == nil {
				raw = jsontext.Value(slices.Clone(val))
			}
		}
		if err != nil {
			lastErrs = []string{"Invalid JSON: " + err.Error()}
			attempt = retryPrompt(base, lastErrs)
			continue
		}
		errs := schema.Validate(parsed)
		if len(errs) == 0 {
			return raw, nil
		}
		lastErrs = errs
		attempt = retryPrompt(base, lastErrs)
	}
	return nil, &ResponseError{LastResponse: lastResponse, ValidationErrors: lastErrs}
}

// extractFencedJSON matches ```` ```(?:json)?[ \t]*\n([\s\S]*?)\n``` ```` without regex backtracking.
func extractFencedJSON(text string) (string, bool) {
	search := 0
	for search < len(text) {
		idx := strings.Index(text[search:], "```")
		if idx < 0 {
			return "", false
		}
		p := search + idx + 3
		if strings.HasPrefix(text[p:], "json") {
			p += 4
		}
		for p < len(text) && (text[p] == ' ' || text[p] == '\t') {
			p++
		}
		if p < len(text) && text[p] == '\n' {
			bodyStart := p + 1
			closeIdx := strings.Index(text[bodyStart:], "\n```")
			if closeIdx >= 0 {
				return strings.TrimSpace(text[bodyStart : bodyStart+closeIdx]), true
			}
			return "", false
		}
		// One further and not three: a fence of four backticks opens at its second one.
		search += idx + 1
	}
	return "", false
}

// canStartJSONContainer quickly rejects prose braces/brackets (such as "{unclosed" or "[note]") before invoking jsontext.Decoder, avoiding SyntacticError allocations on non-JSON prose.
func canStartJSONContainer(s string) bool {
	if len(s) < 2 {
		return false
	}
	open := s[0]
	j := 1
	for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\r' || s[j] == '\n') {
		j++
	}
	if j >= len(s) {
		return false
	}
	c := s[j]
	if open == '{' {
		return c == '"' || c == '}'
	}
	return c == ']' || c == '{' || c == '[' || c == '"' || c == 't' || c == 'f' || c == 'n' || c == '-' || (c >= '0' && c <= '9')
}

// ExtractJSON pulls the JSON payload out of a session reply: a fenced code block if present, otherwise the first balanced object or array that parses, otherwise the trimmed text.
func ExtractJSON(text string) string {
	if fenced, ok := extractFencedJSON(text); ok {
		return fenced
	}
	source := strings.TrimSpace(text)
	nextBrace := strings.IndexByte(source, '{')
	nextBracket := strings.IndexByte(source, '[')
	if nextBrace < 0 && nextBracket < 0 {
		return source
	}
	var sc *extractScanner
	defer func() {
		if sc != nil {
			extractScannerPool.Put(sc)
		}
	}()
	for nextBrace >= 0 || nextBracket >= 0 {
		var i int
		if nextBrace >= 0 && (nextBracket < 0 || nextBrace < nextBracket) {
			i = nextBrace
			if rel := strings.IndexByte(source[i+1:], '{'); rel >= 0 {
				nextBrace = i + 1 + rel
			} else {
				nextBrace = -1
			}
		} else {
			i = nextBracket
			if rel := strings.IndexByte(source[i+1:], '['); rel >= 0 {
				nextBracket = i + 1 + rel
			} else {
				nextBracket = -1
			}
		}
		if !canStartJSONContainer(source[i:]) {
			continue
		}
		if sc == nil {
			sc = extractScannerPool.Get().(*extractScanner)
		}
		sc.sr.Reset(source[i:])
		if sc.dec == nil {
			sc.dec = jsontext.NewDecoder(&sc.sr, extractJSONOpts)
		} else {
			sc.dec.Reset(&sc.sr, extractJSONOpts)
		}
		if err := sc.dec.SkipValue(); err == nil {
			end := i + int(sc.dec.InputOffset())
			if end > i && end <= len(source) {
				return strings.TrimSpace(source[i:end])
			}
		}
	}
	return source
}
