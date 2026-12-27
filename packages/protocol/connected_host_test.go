package protocol

import (
	"strings"
	"testing"
)

// A name that two hosts share must never pick one of them, and an ID wins over a host that has it as its name.
func TestFindConnectedHost(t *testing.T) {
	hosts := []ConnectedHost{
		{ID: "one", ServerID: "srv-1", Name: "Studio"},
		{ID: "two", ServerID: "srv-2", Name: "studio"},
		{ID: "three", ServerID: "srv-3", Name: "Build box"},
		{ID: "four", ServerID: "srv-4", Name: "one"},
		{ID: "five", Name: ""},
	}
	for ref, want := range map[string]string{"two": "two", "srv-2": "two", " build BOX ": "three", "one": "one"} {
		if h, err := FindConnectedHost(hosts, ref); err != nil || h.ID != want {
			t.Errorf("%q = %q, %v, want %q", ref, h.ID, err, want)
		}
	}
	if _, err := FindConnectedHost(hosts, "Studio"); err == nil || !strings.Contains(err.Error(), "one, two") {
		t.Errorf("a name of two hosts: %v", err)
	}
	for _, ref := range []string{"", "attic"} {
		if h, err := FindConnectedHost(hosts, ref); err == nil {
			t.Errorf("%q = %+v", ref, h)
		}
	}
}
