//go:build !js

package store

import (
	"testing"
	"time"
)

func TestPushedNotificationsOutliveTheStore(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	first := PushedNotification{Target: "terminal:t1", ID: "terminal:w1:t1", Reason: "finished", At: time.Now().UTC()}
	second := first
	second.Reason, second.At = "needs_input", first.At.Add(time.Nanosecond)
	other := PushedNotification{Target: "session:s1", ID: "session:s1", Reason: "permission", At: first.At.Add(time.Second)}
	for _, n := range []PushedNotification{first, second, other} {
		if err := st.SavePushedNotification(n); err != nil {
			t.Fatal(err)
		}
	}
	// The dismissal of the first one ends after the second one went out.
	if err := st.DeletePushedNotification(first); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.PushedNotifications()
	if err != nil || len(got) != 2 || got[0] != second || got[1] != other {
		t.Fatalf("notifications = %+v, %v", got, err)
	}
	if err := st.DeletePushedNotification(second); err != nil {
		t.Fatal(err)
	}
	if got, err := st.PushedNotifications(); err != nil || len(got) != 1 || got[0] != other {
		t.Errorf("after one was taken back: %+v, %v", got, err)
	}
}
