package protocol

import (
	"strings"
	"testing"
)

func TestDoneStampStaysTheSame(t *testing.T) {
	// Saved marks and apps of other versions hold this sum, so it may never change.
	const want = "e4bc65f0e4aacfdcbd4f33033ac82693791bde0fc9e226952553a81e12b3aa36"
	stamp := DoneStamp(map[string]DonePosition{"se-2": {Epoch: 1, Sequence: 7, Status: SessionStatusIdle, Failure: "no key"}, "se-1": {Sequence: 4, Status: SessionStatusIdle}})
	if stamp != want {
		t.Fatalf("stamp %s, want %s", stamp, want)
	}
	for given, ok := range map[string]bool{stamp: true, "": true, "done": false, stamp[:62]: false, strings.ToUpper(stamp): false, stamp + "00": false} {
		if err := (WorkspaceDoneRequest{WorkspaceID: "ws", Stamp: given}).Check(); (err == nil) != ok {
			t.Errorf("stamp %q: %v", given, err)
		}
	}
}
