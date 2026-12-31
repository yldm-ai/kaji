package protocol

import "testing"

func TestCurrentBranch(t *testing.T) {
	for _, c := range []struct{ made, now, want string }{
		{"main", "feat/pay", "feat/pay"},
		{"", "trunk", "trunk"},
		{"develop", "(detached)", "develop"},
		{"main", "", "main"},
	} {
		w := Workspace{Branch: c.made, CheckoutStatus: &CheckoutStatus{Branch: c.now}}
		if got := w.CurrentBranch(); got != c.want {
			t.Errorf("made on %q and now on %q: %q, want %q", c.made, c.now, got, c.want)
		}
	}
	if got := (Workspace{Branch: "main"}).CurrentBranch(); got != "main" {
		t.Errorf("before the checkout was read: %q", got)
	}
}
