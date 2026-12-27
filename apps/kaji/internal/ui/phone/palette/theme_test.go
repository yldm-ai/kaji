package palette

import "testing"

func BenchmarkPhoneTheme(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = PhoneTheme("")
		_ = PhoneTheme("claude")
	}
}
