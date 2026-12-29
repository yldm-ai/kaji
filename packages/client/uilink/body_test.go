package uilink

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type hangsUp struct{ bodies []io.ReadCloser }

// RoundTrip gives up before it has sent the body, which a transport may still read then.
func (h *hangsUp) RoundTrip(req *http.Request) (*http.Response, error) {
	h.bodies = append(h.bodies, req.Body)
	return nil, errors.New("hung up")
}

func TestACommandKeepsItsBodyAfterItsCallEnded(t *testing.T) {
	h := &hangsUp{}
	c := &Client{http: &http.Client{Transport: h}}
	for _, op := range []string{"first", "other"} {
		if _, err := c.Run(context.Background(), Command{Op: op}); err == nil {
			t.Fatal("the call did not fail")
		}
	}
	if b, err := io.ReadAll(h.bodies[0]); err != nil || !strings.Contains(string(b), `"first"`) {
		t.Fatalf("the first command is now %s, %v", b, err)
	}
}
