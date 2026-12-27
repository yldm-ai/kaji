package protocol

import (
	"net/url"
	"slices"
	"testing"
)

func TestModelServices(t *testing.T) {
	apis := []string{KajiAgentAPIChat, KajiAgentAPIResponses, KajiAgentAPIAnthropic, KajiAgentAPIGateway}
	seen := map[string]bool{}
	for _, s := range ModelServices {
		if s.ID == "" || s.Name == "" || seen[s.ID] || !slices.Contains(apis, s.API) {
			t.Errorf("%+v", s)
		}
		seen[s.ID] = true
		local := false
		if s.BaseURL != "" {
			u, err := url.Parse(s.BaseURL)
			if err != nil || u.Host == "" {
				t.Errorf("%s: address %q", s.ID, s.BaseURL)
				continue
			}
			local = u.Hostname() == "127.0.0.1"
			if !local && u.Scheme != "https" {
				t.Errorf("%s gets its key over %s", s.ID, u.Scheme)
			}
		}
		if (s.KeyURL == "") != local {
			t.Errorf("%s: page of keys %q", s.ID, s.KeyURL)
		}
		if got, ok := ModelServiceAt(s.API, s.BaseURL+"/"); s.BaseURL != "" && (!ok || got.ID != s.ID) {
			t.Errorf("the service at %s is %q", s.BaseURL, got.ID)
		}
	}
	for want, at := range map[string][2]string{"openai": {KajiAgentAPIResponses, ""}, "anthropic": {KajiAgentAPIAnthropic, " "}, "deepseek": {KajiAgentAPIAnthropic, "https://API.deepseek.com/"}, "": {KajiAgentAPIChat, "https://models.example.com/v1"}} {
		if got, ok := ModelServiceAt(at[0], at[1]); got.ID != want || ok != (want != "") {
			t.Errorf("ModelServiceAt(%q, %q) = %q", at[0], at[1], got.ID)
		}
	}
}
