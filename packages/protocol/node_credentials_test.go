package protocol

import "testing"

func TestNodeCredentialsConfig(t *testing.T) {
	s, err := NodeCredentialsConfig{Repos: []string{"Acme/App", "acme/app"}}.Resolve()
	if err != nil || !s.Enabled || !s.Automatic || s.QuotaUSD != UnlimitedEveryAPIQuotaUSD || !s.DeployKeys || !s.InstallAgents || len(s.Repos) != 1 {
		t.Fatalf("defaults = %+v %v", s, err)
	}
	for _, chosen := range []bool{true, false} {
		if s, err := (NodeCredentialsConfig{Enabled: &chosen}).Resolve(); err != nil || s.Enabled != chosen || s.Automatic {
			t.Errorf("enabled: %v = %+v, %v", chosen, s, err)
		}
	}
	negative := -2.0
	tool := NodeToolCredential{Name: "npm", Issue: "a", Revoke: "b", File: ".npmrc"}
	with := func(change func(*NodeToolCredential)) NodeCredentialsConfig {
		c := tool
		change(&c)
		return NodeCredentialsConfig{Tools: []NodeToolCredential{c}}
	}
	for name, c := range map[string]NodeCredentialsConfig{
		"quota": {EveryAPIQuotaUSD: &negative}, "github": {GitHub: "token"}, "repo": {Repos: []string{"https://github.com/acme/app"}},
		"app-no-key": {GitHubApp: CloudGitHubApp{ID: 7}},
		"app-no-id":  {GitHubApp: CloudGitHubApp{KeyFile: "/key.pem"}},
		"read-repo":  {ReadRepos: &[]string{"https://github.com/acme/priv"}},
		"twice":      {Tools: []NodeToolCredential{tool, tool}},
		"name":       with(func(c *NodeToolCredential) { c.Name = "../x" }),
		"revoke":     with(func(c *NodeToolCredential) { c.Revoke = "" }),
		"outside":    with(func(c *NodeToolCredential) { c.File = "../.npmrc" }),
		"root":       with(func(c *NodeToolCredential) { c.File = "/etc/npmrc" }),
	} {
		if _, err := c.Resolve(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	readRepos := []string{"Acme/Priv", "acme/priv"}
	s, err = NodeCredentialsConfig{
		GitHub:    "off",
		GitHubApp: CloudGitHubApp{ID: 7, KeyFile: "/key.pem"},
		ReadRepos: &readRepos,
	}.Resolve()
	if err != nil || !s.GitHubOff || s.DeployKeys || s.GitHubApp.ID != 7 || !s.ReadReposSet || len(s.ReadRepos) != 1 || s.ReadRepos[0] != "Acme/Priv" {
		t.Fatalf("github app/read_repos = %+v, %v", s, err)
	}
	if _, err := with(func(*NodeToolCredential) {}).Resolve(); err != nil {
		t.Error(err)
	}
	for _, quota := range []float64{UnlimitedEveryAPIQuotaUSD, 0, 20} {
		if s, err := (NodeCredentialsConfig{EveryAPIQuotaUSD: &quota}).Resolve(); err != nil || s.QuotaUSD != quota {
			t.Errorf("a quota of %v = %v, %v", quota, s.QuotaUSD, err)
		}
	}
}
