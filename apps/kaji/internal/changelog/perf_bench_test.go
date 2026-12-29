package changelog

import "testing"

func BenchmarkReleases(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Releases()
	}
}

func BenchmarkLatest(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Latest()
	}
}

func BenchmarkCollect(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Collect(files); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParse(b *testing.B) {
	source, err := Collect(files)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Parse(source)
	}
}

func BenchmarkNewerThan(b *testing.B) {
	pairs := [][2]string{
		{"0.10.2.15", "0.9.9.100"},
		{"1.2.3", "1.2.3"},
		{"0.1.0.10", "0.1.0.9"},
		{"2.0.0-rc.1", "1.9.9"},
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p := pairs[i%len(pairs)]
		_ = NewerThan(p[0], p[1])
	}
}
