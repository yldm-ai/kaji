//go:build !js

package devices

import "testing"

func BenchmarkParseInstalledSims(b *testing.B) {
	raw := []byte(benchSimctlJSON)
	b.ReportAllocs()
	for b.Loop() {
		got := parseInstalledSims(raw)
		if len(got) != 6 {
			b.Fatalf("len=%d", len(got))
		}
	}
}
