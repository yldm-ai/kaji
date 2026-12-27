//go:build !js

package server

import (
	"maps"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The settings form of the built-in agent sends its key alone, because the daemon never tells it the other variables.
func TestKajiAgentKeyKeepsTheOtherVariables(t *testing.T) {
	const key, headers = protocol.KajiAgentAPIKeyEnv, protocol.KajiAgentHeadersEnv
	config := func(env map[string]string) protocol.DaemonConfig {
		return protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"kaji": {Env: env}}}
	}
	for _, c := range []struct {
		name                 string
		previous, sent, want map[string]string
	}{
		{"nothing sent", map[string]string{key: "old", "A": "1"}, nil, map[string]string{key: "old", "A": "1"}},
		{"a new key", map[string]string{key: "old", "A": "1"}, map[string]string{key: "new"}, map[string]string{key: "new", "A": "1"}},
		{"the first key", nil, map[string]string{key: "new"}, map[string]string{key: "new"}},
		{"the key removed", map[string]string{key: "old", "A": "1"}, map[string]string{key: ""}, map[string]string{"A": "1"}},
		{"another secret alone", map[string]string{protocol.NSGoBotAccessEnv: "old", "A": "1"}, map[string]string{protocol.NSGoBotAccessEnv: "new"}, map[string]string{protocol.NSGoBotAccessEnv: "new", "A": "1"}},
		{"key and headers", map[string]string{key: "old", "A": "1"}, map[string]string{key: "new", headers: "X-A: 1"}, map[string]string{key: "new", headers: "X-A: 1", "A": "1"}},
		{"a kept header, a new and a removed one", map[string]string{key: "old", headers: "X-A: 1\nX-B: 2\n"}, map[string]string{headers: "X-A: " + protocol.KeptHeaderValue + "\nX-C: 3\nX-D: " + protocol.KeptHeaderValue}, map[string]string{key: "old", headers: "X-A: 1\nX-C: 3\n"}},
		{"the headers removed", map[string]string{key: "old", headers: "X-A: 1"}, map[string]string{headers: ""}, map[string]string{key: "old"}},
		{"a whole environment", map[string]string{key: "old", "A": "1"}, map[string]string{key: "new", "B": "2"}, map[string]string{key: "new", "B": "2"}},
	} {
		previous := config(maps.Clone(c.previous))
		next := config(c.sent)
		preserveEnvironments(&next, previous)
		if got := next.Providers["kaji"].Env; !maps.Equal(got, c.want) {
			t.Errorf("%s: env = %v, want %v", c.name, got, c.want)
		}
		if !maps.Equal(previous.Providers["kaji"].Env, c.previous) {
			t.Errorf("%s: the previous config changed", c.name)
		}
	}
}

// Clients never get the variables, only whether one of the known secrets is saved.
func TestPublicConfigSaysWhetherASecretIsSaved(t *testing.T) {
	config := func(env map[string]string) protocol.DaemonConfig {
		return protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"kaji": {Env: env}}}
	}
	for _, c := range []struct {
		env  map[string]string
		want bool
	}{
		{nil, false},
		{map[string]string{"A": "1", protocol.KajiAgentAPIKeyEnv: ""}, false},
		{map[string]string{protocol.KajiAgentAPIKeyEnv: "key"}, true},
	} {
		saved := config(c.env)
		public := publicDaemonConfig(saved)
		if p := public.Providers["kaji"]; p.HasSecret != c.want || p.Env != nil {
			t.Errorf("env %v is shown as %+v", c.env, p)
		}
		// What a client sends back must not end up in the stored config.
		preserveEnvironments(&public, saved)
		if public.Providers["kaji"].HasSecret {
			t.Errorf("env %v: the flag was kept", c.env)
		}
	}
}

// The key and the headers were entered for one service, so another one gets neither, also when an older client does not know that there are headers.
func TestAnotherServiceGetsNoSecrets(t *testing.T) {
	const key, headers = protocol.KajiAgentAPIKeyEnv, protocol.KajiAgentHeadersEnv
	config := func(url string, env map[string]string) protocol.DaemonConfig {
		return protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"kaji-home": {Extends: "kaji", Options: map[string]any{protocol.KajiAgentOptionBaseURL: url}, Env: env}}}
	}
	saved := map[string]string{key: "old", headers: "X-A: 1", "A": "1"}
	for _, c := range []struct {
		url        string
		sent, want map[string]string
	}{
		{"https://one.example.com/other/v1", nil, saved},
		{"https://two.example.com/v1", nil, map[string]string{"A": "1"}},
		{"https://two.example.com/v1", map[string]string{key: "new"}, map[string]string{key: "new", "A": "1"}},
		{"https://two.example.com/v1", map[string]string{headers: "X-A: " + protocol.KeptHeaderValue}, map[string]string{"A": "1"}},
	} {
		next := config(c.url, c.sent)
		preserveEnvironments(&next, config("https://one.example.com/v1", saved))
		if got := next.Providers["kaji-home"].Env; !maps.Equal(got, c.want) {
			t.Errorf("%s with %v: env = %v, want %v", c.url, c.sent, got, c.want)
		}
	}
	public := publicDaemonConfig(config("", saved)).Providers["kaji-home"]
	if len(public.HeaderNames) != 1 || public.HeaderNames[0] != "X-A" || public.Env != nil {
		t.Errorf("clients see %+v", public)
	}
}

// The key of a search service goes to no other one, and the model service may change without it.
func TestAnotherSearchServiceGetsNoKey(t *testing.T) {
	const key, search = protocol.KajiAgentAPIKeyEnv, protocol.KajiAgentSearchKeyEnv
	config := func(service, address, model string, env map[string]string) protocol.DaemonConfig {
		options := protocol.SetKajiAgentWeb(map[string]any{protocol.KajiAgentOptionBaseURL: model}, service, address, false)
		return protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"kaji": {Options: options, Env: env}}}
	}
	saved := map[string]string{key: "model", search: "search"}
	previous := config(protocol.KajiAgentSearchBrave, "", "https://one.example.com/v1", saved)
	for _, c := range []struct {
		service, model string
		sent, want     map[string]string
	}{
		{protocol.KajiAgentSearchBrave, "https://one.example.com/v1", nil, saved},
		{protocol.KajiAgentSearchBrave, "https://two.example.com/v1", nil, map[string]string{search: "search"}},
		{protocol.KajiAgentSearchTavily, "https://one.example.com/v1", nil, map[string]string{key: "model"}},
		{protocol.KajiAgentSearchTavily, "https://one.example.com/v1", map[string]string{search: "new"}, map[string]string{key: "model", search: "new"}},
		{"", "https://one.example.com/v1", nil, map[string]string{key: "model"}},
	} {
		next := config(c.service, "", c.model, c.sent)
		preserveEnvironments(&next, previous)
		if got := next.Providers["kaji"].Env; !maps.Equal(got, c.want) {
			t.Errorf("%q at %s with %v: env = %v, want %v", c.service, c.model, c.sent, got, c.want)
		}
	}
	public := publicDaemonConfig(config(protocol.KajiAgentSearchBrave, "", "", map[string]string{search: "search"})).Providers["kaji"]
	if !public.HasSearchKey || public.HasSecret || public.Env != nil {
		t.Errorf("clients see %+v", public)
	}
}
