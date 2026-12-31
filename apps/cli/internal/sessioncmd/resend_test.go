package sessioncmd

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
)

// An answer counts although the daemon closed the connection right after it.
func TestAnAnswerEndsTheWaitOfALostConnection(t *testing.T) {
	c := &runConn{Client: client.New(client.Options{}, client.EventHandlers{})}
	asked := 0
	if err := c.goOn(t.Context(), time.Now().Add(time.Second), func(bool) error { asked++; return nil }); err != nil || asked != 1 {
		t.Fatalf("asked %d times, %v", asked, err)
	}
}
