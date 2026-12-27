package company

import "testing"

func TestProjectPlaceOfAWindowsHost(t *testing.T) {
	for path, want := range map[string]string{
		`C:\work\shop`:  "work/shop",
		"C:/work/shop":  "work/shop",
		"/srv/app/shop": "app/shop",
	} {
		if got := ProjectPlace(path); got != want {
			t.Errorf("ProjectPlace(%q) = %q, want %q", path, got, want)
		}
	}
}
