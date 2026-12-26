package store

import (
	"fmt"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAddProjectAddsAPathOnce(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const callers = 16
	ids, added := make([]string, callers), make([]bool, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			p, ok, err := st.AddProject(protocol.Project{ID: fmt.Sprintf("proj-%d", i), Name: "repo", Path: "/repo"})
			if err != nil {
				t.Errorf("add: %v", err)
			}
			ids[i], added[i] = p.ID, ok
		})
	}
	wg.Wait()
	n := 0
	for i := range callers {
		if added[i] {
			n++
		}
		if ids[i] != ids[0] {
			t.Errorf("got projects %s and %s for one path", ids[0], ids[i])
		}
	}
	if n != 1 {
		t.Errorf("the project was added %d times", n)
	}
}
