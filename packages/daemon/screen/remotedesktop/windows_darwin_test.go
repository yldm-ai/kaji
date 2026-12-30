//go:build darwin && !ios

package remotedesktop

import "testing"

func TestMacWindowID(t *testing.T) {
	for _, w := range []struct {
		pid, place int
		title      string
	}{{12, 0, "a: b"}, {12, 3, ""}, {7, wholeApp, ""}} {
		pid, place, title, ok := parseMacWindowID(macWindowID(w.pid, w.place, w.title))
		if !ok || pid != w.pid || place != w.place || title != w.title {
			t.Errorf("%+v came back as %d, %d, %q, %v", w, pid, place, title, ok)
		}
	}
	for _, id := range []string{"", "x", "12", "0:1:a", "-4:1:a", "12:-2:a", "12:x:a"} {
		if _, _, _, ok := parseMacWindowID(id); ok {
			t.Errorf("takes %q", id)
		}
	}
}

func TestPlaceOf(t *testing.T) {
	for _, c := range []struct {
		name   string
		titles []string
		place  int
		title  string
		want   int
	}{
		{"where it was", []string{"a", "b"}, 1, "b", 1},
		{"another came to the front", []string{"c", "a", "b"}, 1, "b", 2},
		{"two of one title", []string{"a", "a"}, 1, "a", 1},
		{"another title now", []string{"a", "b*"}, 1, "b", 1},
		{"closed", []string{"a"}, 1, "b", -1},
	} {
		if got := placeOf(c.titles, c.place, c.title); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// TestMacWindowsAreListed only reads: it brings nothing to the front.
func TestMacWindowsAreListed(t *testing.T) {
	b := &macBackend{}
	if _, input := b.Permissions(); input != "granted" {
		t.Skip("no Accessibility grant")
	}
	list, err := b.Windows()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, w := range list {
		if w.App == "" || seen[w.ID] {
			t.Errorf("a window without an app or with the ID of another one, of %d", len(list))
		}
		seen[w.ID] = true
	}
}
