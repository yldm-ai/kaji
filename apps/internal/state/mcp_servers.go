package state

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// McpDraft is an MCP server as its form shows it: one line with the command or URL, and one line for each environment variable (NAME=value) or header (Name: value).
type McpDraft struct {
	Target string
	Values string
}

// IsURL reports whether the draft is a server reached at a URL, whose values are headers.
func (d McpDraft) IsURL() bool {
	t := strings.ToLower(strings.TrimSpace(d.Target))
	return strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://")
}

// McpDraftOf is the form's text for a saved server.
func McpDraftOf(c protocol.McpServerConfig) McpDraft {
	values, sep := c.Env, "="
	if c.URL != "" {
		values, sep = c.Headers, ": "
	}
	var lines []string
	for _, k := range slices.Sorted(maps.Keys(values)) {
		lines = append(lines, k+sep+mcpValue(values[k]))
	}
	return McpDraft{Target: McpTarget(c), Values: strings.Join(lines, "\n")}
}

// isPlainMcpWord reports whether w matches `^([A-Za-z0-9_./:=@,+%~-]|\$?\{[A-Za-z0-9_-]+\})+$`, which the shell rules leave as it is while keeping "${NAME}" secrets and "{NAME}" directory inputs readable.
func isPlainMcpWord(w string) bool {
	if len(w) == 0 {
		return false
	}
	for i := 0; i < len(w); {
		c := w[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '/' || c == ':' || c == '=' || c == '@' ||
			c == ',' || c == '+' || c == '%' || c == '~' || c == '-' {
			i++
			continue
		}
		if c == '$' {
			i++
			if i >= len(w) || w[i] != '{' {
				return false
			}
			c = '{'
		}
		if c == '{' {
			i++
			start := i
			for i < len(w) {
				ch := w[i]
				if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
					i++
					continue
				}
				break
			}
			if i == start || i >= len(w) || w[i] != '}' {
				return false
			}
			i++
			continue
		}
		return false
	}
	return true
}

// McpTarget is the command line or URL of a server.
func McpTarget(c protocol.McpServerConfig) string {
	if c.URL != "" {
		return c.URL
	}
	if c.Command == "" {
		return ""
	}
	quote := func(w string) string {
		if isPlainMcpWord(w) {
			return w
		}
		q, err := syntax.Quote(w, syntax.LangPOSIX)
		if err != nil {
			return w
		}
		return q
	}
	if len(c.Args) == 0 {
		return quote(c.Command)
	}
	total := len(c.Command)
	for _, a := range c.Args {
		total += 1 + len(a)
	}
	var b strings.Builder
	b.Grow(total)
	b.WriteString(quote(c.Command))
	for _, a := range c.Args {
		b.WriteByte(' ')
		b.WriteString(quote(a))
	}
	return b.String()
}

// ErrMcpValues says that a line of a draft's values is not a name and a value.
var ErrMcpValues = errors.New("invalid value line")

// Config parses the draft over prev, the server it edits, whose remaining settings it keeps.
func (d McpDraft) Config(prev protocol.McpServerConfig) (protocol.McpServerConfig, error) {
	c, err := d.parse(prev)
	if err != nil {
		return c, err
	}
	return protocol.NormalizeMcpServer(c)
}

// mcpWords are the words of a command line by the shell's rules. A variable stays as "${NAME}", which names a secret, and a leading "~" stays as it was typed: the home folder is that of the host, not of this device.
func mcpWords(line string) ([]string, error) {
	var words []*syntax.Word
	for w, err := range syntax.NewParser().WordsSeq(strings.NewReader(line)) {
		if err != nil {
			return nil, err
		}
		if lit, ok := w.Parts[0].(*syntax.Lit); ok && strings.HasPrefix(lit.Value, "~") {
			lit.Value = `\` + lit.Value
		}
		words = append(words, w)
	}
	return expand.Fields(&expand.Config{Env: expand.FuncEnviron(func(name string) string {
		if name == "IFS" {
			// Unset, so words split on the default blanks.
			return ""
		}
		return "${" + name + "}"
	})}, words...)
}

// mcpValue is value as one line of a draft: in quotes when it has several lines, as a key in a file has, or when it would read as such a value.
func mcpValue(value string) string {
	if _, quoted := unquoteMcpValue(value); quoted || strings.ContainsAny(value, "\r\n") {
		return strconv.Quote(value)
	}
	return value
}

// unquoteMcpValue reads what mcpValue has put in quotes. Any other text in quotes keeps them.
func unquoteMcpValue(value string) (string, bool) {
	if !strings.HasPrefix(value, `"`) {
		return value, false
	}
	if text, err := strconv.Unquote(value); err == nil && (strings.ContainsAny(text, "\r\n") || strings.HasPrefix(text, `"`)) {
		return text, true
	}
	return value, false
}

func (d McpDraft) parse(prev protocol.McpServerConfig) (protocol.McpServerConfig, error) {
	out := protocol.McpServerConfig{AlwaysLoad: prev.AlwaysLoad}
	sep := "="
	if d.IsURL() {
		sep = ":"
		out.URL = strings.TrimSpace(d.Target)
		if prev.URL != "" {
			out.Type = prev.Type
		}
	} else {
		words, err := mcpWords(d.Target)
		if err != nil {
			return out, err
		}
		if len(words) > 0 {
			out.Command, out.Args = words[0], words[1:]
		}
	}
	values := map[string]string{}
	for line := range strings.Lines(d.Values) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, sep)
		if name = strings.TrimSpace(name); !ok || name == "" {
			return out, ErrMcpValues
		}
		values[name], _ = unquoteMcpValue(strings.TrimSpace(value))
	}
	if len(values) > 0 {
		if out.URL != "" {
			out.Headers = values
		} else {
			out.Env = values
		}
	}
	return out, nil
}

// ListMcpServers hands the shared MCP servers of one scope to done on the UI thread.
func (s *AppState) ListMcpServers(scope protocol.SecretScope, scopeID string, done func([]protocol.SharedMcpServer)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		list, err := cl.ListMcpServers(ctx, scope, scopeID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done(list)
		})
	}()
}

// SaveMcpServer adds a shared MCP server or replaces the one of its scope and name, and calls done on success.
func (s *AppState) SaveMcpServer(srv protocol.SharedMcpServer, done func()) {
	s.SaveMcpServers([]protocol.SharedMcpServer{srv}, func(_, refused []protocol.SharedMcpServer) {
		if len(refused) == 0 {
			done()
		}
	})
}

// SaveMcpServers is SaveMcpServer for several servers. It says why each of those that the host refused was not saved, and calls done with both kinds once all were tried.
func (s *AppState) SaveMcpServers(list []protocol.SharedMcpServer, done func(saved, refused []protocol.SharedMcpServer)) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		var saved, refused []protocol.SharedMcpServer
		var problems []string
		for _, srv := range list {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, err := cl.SaveMcpServer(ctx, srv)
			cancel()
			if err == nil {
				saved = append(saved, srv)
				continue
			}
			refused = append(refused, srv)
			if problem := err.Error(); len(list) > 1 {
				problems = append(problems, srv.Name+": "+problem)
			} else {
				problems = append(problems, problem)
			}
		}
		s.Scope.Post(func() {
			for _, problem := range problems {
				s.NotifyError(problem)
			}
			done(saved, refused)
		})
	}()
}

// DeleteMcpServer removes a shared MCP server and calls done on success.
func (s *AppState) DeleteMcpServer(srv protocol.SharedMcpServer, done func()) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.DeleteMcpServer(ctx, srv.Scope, srv.ScopeID, srv.Name)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done()
		})
	}()
}

// McpOutcome is what a test of a server or a sign-in to it came to, in the app's language.
type McpOutcome struct {
	OK   bool
	Text string
	// NeedsSignIn means the server works once somebody signed in to it.
	NeedsSignIn bool
	Tools       []protocol.McpTool
}

func (s *AppState) mcpOutcome(res protocol.McpServerTestResponse, err error) McpOutcome {
	switch {
	case err != nil:
		return McpOutcome{Text: err.Error()}
	case res.NeedsSignIn:
		return McpOutcome{Text: locales.McpNeedsSignIn(s.Scope), NeedsSignIn: true}
	case res.Error != "":
		return McpOutcome{Text: res.Error}
	}
	return McpOutcome{OK: true, Text: locales.McpWorks(s.Scope, len(res.Tools)), Tools: res.ToolList()}
}

// SignInMcpServer opens the sign-in page of a server in the browser and hands done the outcome. The returned function gives up the wait for the user, after which done is not called.
func (s *AppState) SignInMcpServer(srv protocol.SharedMcpServer, done func(McpOutcome)) (giveUp func()) {
	cl := s.Client()
	if cl == nil {
		// The answer comes after the caller has shown that it waits for one, as every other does.
		s.Scope.Post(func() { done(McpOutcome{Text: locales.DaemonNotConnected(s.Scope), NeedsSignIn: true}) })
		return func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	go func() {
		defer cancel()
		res, err := cl.SignInMcpServer(ctx, srv, func(page string) {
			s.Scope.Post(func() { s.Scope.OpenURL(page, nil) })
		})
		if errors.Is(err, context.Canceled) {
			return
		}
		s.Scope.Post(func() {
			out := s.mcpOutcome(res, err)
			// A sign-in that failed can be tried again.
			out.NeedsSignIn = !out.OK
			done(out)
		})
	}()
	return cancel
}

// SignOutMcpServer drops the host's sign-in to a server and calls done on success.
func (s *AppState) SignOutMcpServer(srv protocol.SharedMcpServer, done func()) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.SignOutMcpServer(ctx, srv)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done()
		})
	}()
}

// TestMcpServer lets the host start or reach a server and hands done the outcome.
func (s *AppState) TestMcpServer(srv protocol.SharedMcpServer, done func(McpOutcome)) {
	cl := s.Client()
	if cl == nil {
		done(McpOutcome{Text: locales.DaemonNotConnected(s.Scope)})
		return
	}
	go func() {
		// The host gives a server a minute, which may include its download.
		ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancel()
		res, err := cl.TestMcpServer(ctx, srv)
		s.Scope.Post(func() { done(s.mcpOutcome(res, err)) })
	}()
}
