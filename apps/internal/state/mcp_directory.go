package state

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// McpSetup is a server of the directory on its way into the form of an MCP server: who published it, and the values its command or address still needs.
type McpSetup struct {
	Entry  protocol.McpDirectoryEntry
	Inputs []protocol.McpDirectoryInput
}

// CanFindMcpServers reports whether the host searches the directory of MCP servers.
func (s *AppState) CanFindMcpServers() bool { return s.ServerInfo.Get().Features.McpDirectory }

// SearchMcpDirectory lets the host search the directory and hands done a page of it on the UI thread.
func (s *AppState) SearchMcpDirectory(query, cursor string, done func(protocol.McpDirectorySearchResponse, error)) {
	cl := s.Client()
	if cl == nil {
		done(protocol.McpDirectorySearchResponse{}, errors.New("not connected"))
		return
	}
	go func() {
		// The host gives the directory 15 seconds.
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := cl.SearchMcpDirectory(ctx, query, cursor)
		s.Scope.Post(func() { done(res, err) })
	}()
}

// McpServerNameFor is a name for a server of the directory that none of taken has: the publisher's own, or the publisher's where that says nothing, as in "com.notion/mcp".
func McpServerNameFor(entry string, taken []protocol.SharedMcpServer) string {
	publisher, name, _ := strings.Cut(entry, "/")
	switch strings.ToLower(name) {
	case "", "mcp", "server", "mcp-server", "mcp_server":
		name = publisher[strings.LastIndex(publisher, ".")+1:]
	}
	name = strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, name), "-")
	name = name[:min(len(name), 60)]
	if !protocol.ValidMcpServerName(name) {
		name = "mcp-server"
	}
	free := func(n string) bool {
		return !slices.ContainsFunc(taken, func(s protocol.SharedMcpServer) bool { return strings.EqualFold(s.Name, n) })
	}
	next := name
	for i := 2; !free(next); i++ {
		next = fmt.Sprintf("%s-%d", name, i)
	}
	return next
}

// McpInputError says that the value of an input is missing, or too short for a secret.
type McpInputError struct {
	Name  string
	Short bool
}

func (e McpInputError) Error() string {
	if e.Short {
		return "the value of " + e.Name + " is too short for a secret"
	}
	return e.Name + " has no value"
}

// secretRef is what a config has in the place of a secret.
func secretRef(name string) string { return "${" + name + "}" }

// namedSecret returns the name in value when it is a reference to a secret and nothing else.
func namedSecret(value string) (string, bool) {
	name, ok := strings.CutPrefix(value, "${")
	name, closed := strings.CutSuffix(name, "}")
	return name, ok && closed && protocol.ValidSecretName(name)
}

func isMcpMarkChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

// fillMcpInputs puts values in the places of the inputs of c. A variable or header whose optional value is missing goes away. Registry texts and values must not add up to the name of a secret that neither the form nor a value shows.
func fillMcpInputs(c protocol.McpServerConfig, inputs []protocol.McpDirectoryInput, values map[string]string) (protocol.McpServerConfig, error) {
	_, allowed := protocol.ExpandMcpSecrets(c, nil)
	inputIdx := make(map[string]int, len(inputs))
	for i := range inputs {
		if _, exists := inputIdx[inputs[i].Name]; !exists {
			inputIdx[inputs[i].Name] = i
		}
	}
	var err error
	// inspect scans s for unescaped `{NAME}` marks matching inputs in one pass without regex allocations.
	inspect := func(s string) (anyMissing, anyRequired bool, firstIdx int) {
		firstIdx = -1
		if len(inputIdx) == 0 || strings.IndexByte(s, '{') < 0 {
			return false, false, -1
		}
		for i := 0; i < len(s); {
			rel := strings.IndexByte(s[i:], '{')
			if rel < 0 {
				break
			}
			pos := i + rel
			j := pos + 1
			for j < len(s) && isMcpMarkChar(s[j]) {
				j++
			}
			if j == pos+1 || j >= len(s) || s[j] != '}' {
				i = pos + 1
				continue
			}
			i = j + 1
			if pos > 0 && s[pos-1] == '$' {
				continue
			}
			name := s[pos+1 : j]
			if idx, ok := inputIdx[name]; ok && values[name] == "" {
				anyMissing = true
				if inputs[idx].Required {
					anyRequired = true
				}
				if firstIdx < 0 || idx < firstIdx {
					firstIdx = idx
				}
			}
		}
		return anyMissing, anyRequired, firstIdx
	}
	fill := func(s string) string {
		if len(inputIdx) == 0 || strings.IndexByte(s, '{') < 0 {
			return s
		}
		if err == nil {
			if _, _, idx := inspect(s); idx >= 0 {
				err = McpInputError{Name: inputs[idx].Name}
			}
		}
		var b strings.Builder
		last := 0
		for i := 0; i < len(s); {
			rel := strings.IndexByte(s[i:], '{')
			if rel < 0 {
				break
			}
			pos := i + rel
			j := pos + 1
			for j < len(s) && isMcpMarkChar(s[j]) {
				j++
			}
			if j == pos+1 || j >= len(s) || s[j] != '}' {
				i = pos + 1
				continue
			}
			i = j + 1
			if pos > 0 && s[pos-1] == '$' {
				continue
			}
			name := s[pos+1 : j]
			if _, ok := inputIdx[name]; !ok {
				continue
			}
			if last == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:pos])
			v := values[name]
			if strings.Contains(v, "${") {
				_, refs := protocol.ExpandMcpSecrets(protocol.McpServerConfig{URL: v}, nil)
				allowed = append(allowed, refs...)
			}
			b.WriteString(v)
			last = j + 1
		}
		if last == 0 {
			return s
		}
		b.WriteString(s[last:])
		return b.String()
	}
	fillMap := func(m map[string]string) map[string]string {
		if len(m) == 0 {
			return nil
		}
		out := make(map[string]string, len(m))
		for _, k := range slices.Sorted(maps.Keys(m)) {
			val := m[k]
			if anyMissing, anyReq, _ := inspect(val); anyMissing && !anyReq {
				continue
			}
			out[k] = fill(val)
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	c.URL = fill(c.URL)
	if len(c.Args) > 0 {
		args := make([]string, len(c.Args))
		for i, a := range c.Args {
			args[i] = fill(a)
		}
		c.Args = args
	}
	c.Env, c.Headers = fillMap(c.Env), fillMap(c.Headers)
	if err != nil {
		return c, err
	}
	_, refs := protocol.ExpandMcpSecrets(c, nil)
	for _, r := range refs {
		if !slices.Contains(allowed, r) {
			return c, ErrMcpValues
		}
	}
	return protocol.NormalizeMcpServer(c)
}

// mcpSetupConfig is the config of a draft with its inputs filled in, and the secrets to save for it by the names that secretName gives them.
func mcpSetupConfig(d McpDraft, prev protocol.McpServerConfig, setup McpSetup, values map[string]string, secretName func(input string) string) (protocol.McpServerConfig, map[string]string, error) {
	cfg, err := d.parse(prev)
	if err != nil {
		return cfg, nil, err
	}
	filled := make(map[string]string, len(setup.Inputs))
	secrets := map[string]string{}
	for _, in := range setup.Inputs {
		v := strings.TrimSpace(values[in.Name])
		if in.Secret && v != "" {
			if _, named := namedSecret(v); !named {
				if len(v) < protocol.MinSecretValueLen {
					return cfg, nil, McpInputError{Name: in.Name, Short: true}
				}
				name := secretName(in.Name)
				secrets[name], v = v, secretRef(name)
			}
		}
		filled[in.Name] = v
	}
	cfg, err = fillMcpInputs(cfg, setup.Inputs, filled)
	return cfg, secrets, err
}

// mcpSecretNames names the secrets of a server after it and the input, unlike any of taken: a secret is also a variable in the environment of every session, where the bare name of an input could replace one that programs read.
func mcpSecretNames(server string, taken []string) func(string) string {
	taken = slices.Clone(taken)
	return func(input string) string {
		name := strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return '_'
		}, strings.ToUpper(server+"_"+input))
		if name[0] >= '0' && name[0] <= '9' {
			name = "MCP_" + name
		}
		next := name
		for i := 2; slices.Contains(taken, next); i++ {
			next = fmt.Sprintf("%s_%d", name, i)
		}
		taken = append(taken, next)
		return next
	}
}

// AddMcpServer saves a server of the directory from its form, with the secrets the user typed in the secret store. It returns what is wrong with the form; then nothing is saved. done runs once the server is saved.
func (s *AppState) AddMcpServer(srv protocol.SharedMcpServer, d McpDraft, setup McpSetup, values map[string]string, done func(protocol.SharedMcpServer)) error {
	prev := srv.Config
	if _, _, err := mcpSetupConfig(d, prev, setup, values, mcpSecretNames(srv.Name, nil)); err != nil {
		return err
	}
	cl := s.askedClient()
	if cl == nil {
		return nil
	}
	values = maps.Clone(values)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		saved, err := func() (protocol.SharedMcpServer, error) {
			own, err := cl.ListSecrets(ctx, srv.Scope, srv.ScopeID)
			if err != nil {
				return srv, err
			}
			if srv.Scope != protocol.SecretScopeDaemon {
				// A project's secret hides the host's of the same name. Not everybody may list those.
				if more, err := cl.ListSecrets(ctx, protocol.SecretScopeDaemon, ""); err == nil {
					own = append(own, more...)
				}
			}
			taken := make([]string, len(own))
			for i, sec := range own {
				taken[i] = sec.Name
			}
			cfg, secrets, err := mcpSetupConfig(d, prev, setup, values, mcpSecretNames(srv.Name, taken))
			if err != nil {
				return srv, err
			}
			srv.Config = cfg
			for _, name := range slices.Sorted(maps.Keys(secrets)) {
				if _, err = cl.SetSecret(ctx, protocol.SecretSetRequest{Scope: srv.Scope, ScopeID: srv.ScopeID, Name: name, Value: secrets[name]}); err != nil {
					break
				}
			}
			if err == nil {
				_, err = cl.SaveMcpServer(ctx, srv)
			}
			if err != nil {
				// The next try picks names again, so what this one saved would stay for nothing.
				for name := range secrets {
					_, _ = cl.DeleteSecret(ctx, srv.Scope, srv.ScopeID, name)
				}
			}
			return srv, err
		}()
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done(saved)
		})
	}()
	return nil
}
