package main

import "testing"

func TestIsCommand(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"status"}, true},
		{[]string{"run", "--provider", "claude", "fix it"}, true},
		{[]string{"--version"}, true},
		{[]string{"--help"}, true},
		{[]string{"/home/dev/project"}, false},
		{[]string{"./project"}, false},
		{[]string{"."}, false},
		{[]string{"kaji://session/1"}, false},
		{[]string{"file:///home/dev/project"}, false},
		{[]string{"--open-project", "/home/dev/project"}, false},
		{[]string{"--gapplication-service"}, false},
	} {
		if got := isCommand(c.args); got != c.want {
			t.Errorf("isCommand(%q) = %v", c.args, got)
		}
	}
}
