//go:build !js

package tailnet

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A node that starts is waited for, and one that only the user can bring up is not.
func TestAwaitRunning(t *testing.T) {
	type answer struct{ state, authURL string }
	for name, c := range map[string]struct {
		answers []answer
		ok      bool
		signIn  bool
	}{
		"runs":                 {answers: []answer{{"Running", ""}}, ok: true},
		"starts":               {answers: []answer{{"NoState", ""}, {"NeedsLogin", ""}, {"Starting", ""}, {"Running", ""}}, ok: true},
		"asks for the sign-in": {answers: []answer{{"Starting", ""}, {"NeedsLogin", "https://login.example"}}, signIn: true},
		"stopped":              {answers: []answer{{"Stopped", ""}}},
	} {
		t.Run(name, func(t *testing.T) {
			asked := 0
			err := awaitRunning(t.Context(), func(context.Context) (string, string, error) {
				if asked == len(c.answers) {
					t.Fatal("asked again after the last answer")
				}
				a := c.answers[asked]
				asked++
				return a.state, a.authURL, nil
			})
			if (err == nil) != c.ok || errors.Is(err, errSignIn) != c.signIn || asked != len(c.answers) {
				t.Errorf("got %v after %d answers", err, asked)
			}
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*runningPoll)
	defer cancel()
	began := time.Now()
	err := awaitRunning(ctx, func(context.Context) (string, string, error) { return "Starting", "", nil })
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 2*time.Second {
		t.Errorf("a node that never runs: %v after %v", err, time.Since(began))
	}
}
