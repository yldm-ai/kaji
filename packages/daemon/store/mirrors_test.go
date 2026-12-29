//go:build !js

package store

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// One mirror whose record does not parse does not stop the others.
func TestAMirrorThatDoesNotParse(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"broken", "whole"} {
		if err := st.SaveMirror(MirrorRecord{Mirror: protocol.MirrorSnapshot{ID: id}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`UPDATE mirrors SET data = '{"mirror":' WHERE id = 'broken'`); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListMirrors(); err != nil || len(list) != 1 || list[0].Mirror.ID != "whole" {
		t.Errorf("mirrors = %+v, %v", list, err)
	}
}
