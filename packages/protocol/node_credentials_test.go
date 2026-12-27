package protocol

import "testing"

func TestNodeCredentialsConfig(t *testing.T) {
	s, err := NodeCredentialsConfig{Repos: []string{"Acme/App", "acme/app"}}.Resolve()
	if err != nil || s.Enabled || s.QuotaUSD != 50 || !s.DeployKeys || !s.InstallAgents || len(s.Repos) != 1 {
		t.Fatalf("defaults = %+v %v", s, err)
	}
	negative := -1.0
	tool := NodeToolCredential{Name: "npm", Issue: "a", Revoke: "b", File: ".npmrc"}
	with := func(change func(*NodeToolCredential)) NodeCredentialsConfig {
		c := tool
		change(&c)
		return NodeCredentialsConfig{Tools: []NodeToolCredential{c}}
	}
	for name, c := range map[string]NodeCredentialsConfig{
		"quota": {EveryAPIQuotaUSD: &negative}, "github": {GitHub: "token"}, "repo": {Repos: []string{"https://github.com/acme/app"}},
		"twice":   {Tools: []NodeToolCredential{tool, tool}},
		"name":    with(func(c *NodeToolCredential) { c.Name = "../x" }),
		"revoke":  with(func(c *NodeToolCredential) { c.Revoke = "" }),
		"outside": with(func(c *NodeToolCredential) { c.File = "../.npmrc" }),
		"root":    with(func(c *NodeToolCredential) { c.File = "/etc/npmrc" }),
	} {
		if _, err := c.Resolve(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := with(func(*NodeToolCredential) {}).Resolve(); err != nil {
		t.Error(err)
	}
}
