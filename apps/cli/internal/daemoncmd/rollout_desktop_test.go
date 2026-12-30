//go:build !js

package daemoncmd

import "testing"

func TestRolloutDesktopFlags(t *testing.T) {
	watch, _, err := NewRolloutCmd().Find([]string{"watch"})
	if err != nil {
		t.Fatal(err)
	}
	if fl := watch.Flags().Lookup("desktop"); fl == nil || fl.DefValue != "true" {
		t.Errorf("a watch does not build the clients by itself: %+v", fl)
	}
	for _, args := range [][]string{
		{"desktop", "now", "--min-free", "-1"},
		{"desktop", "watch", "--max-builds", "-1"},
	} {
		c := NewRolloutCmd()
		c.SetArgs(args)
		if err := c.Execute(); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}
