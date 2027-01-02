package server

import (
	"testing"
	"unicode/utf8"
)

func TestALongNameGoesWithoutItsDomainIntoAPairingLink(t *testing.T) {
	for host, want := range map[string]string{
		"kaji-node-05a664467e28.asia-northeast1-a.c.example.internal": "kaji-node-05a664467e28",
		"studio.local": "studio.local",
		"a-name-of-many-letters-without-any-domain":                                   "a-name-of-many-letter…",
		"gke-production-cluster-europe-default-pool-7f3a91bc-x2kq.c.example.internal": "gke-production-cluste…",
		"Büro-Rechner der Buchhaltung im zweiten Stock":                               "Büro-Rechner der Buc…",
		"会议室里的那台很旧的台式电脑请勿关机":                                                          "会议室里的那台…",
		"": "",
	} {
		if len(want) > maxPairingName || !utf8.ValidString(want) {
			t.Errorf("%q is no name for a link", want)
		}
		if got := pairingName(host); got != want {
			t.Errorf("%q is called %q, want %q", host, got, want)
		}
	}
}
