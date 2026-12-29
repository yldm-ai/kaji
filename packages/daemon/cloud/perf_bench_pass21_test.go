//go:build !js

package cloud

import (
	"testing"
)

func BenchmarkCloud_DeployKeyRefusal(b *testing.B) {
	answer := `{"message":"Validation Failed","errors":[{"resource":"PublicKey","code":"custom","message":"key is already in use"},{"resource":"PublicKey","code":"invalid","message":"key is invalid"},"plain fallback message"]}`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := refusal(answer)
		if got == "" {
			b.Fatal("empty refusal")
		}
	}
}

func BenchmarkCloud_EveryAPITokenScript(b *testing.B) {
	tok := Token{
		Gateway: "https://gateway.example.com",
		Key:     "sk-everyapi-bench-key-0123456789abcdef0123456789abcdef",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := tokenScript(tok)
		if err != nil || len(got) == 0 {
			b.Fatalf("tokenScript failed: %v", err)
		}
	}
}
