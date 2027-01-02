package server

import "testing"

func TestALongNameGoesWithoutItsDomainIntoAPairingLink(t *testing.T) {
	for host, want := range map[string]string{
		"kaji-node-05a664467e28.asia-northeast1-a.c.example.internal": "kaji-node-05a664467e28",
		"studio.local": "studio.local",
		"a-name-of-many-letters-without-any-domain": "a-name-of-many-letters-without-any-domain",
		"": "",
	} {
		if got := pairingName(host); got != want {
			t.Errorf("%q is called %q, want %q", host, got, want)
		}
	}
}
