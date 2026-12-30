package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOrderedPathsPutsGeneratedLast(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "go.sum", Generated: true},
		{Path: "b/z.go"},
		{Path: "a.go"},
		{Path: "b/gen/model.pb.go", Generated: true},
		{Path: "b/a.go"},
	}
	// Tree order: folders first, generated entries after their siblings, generated files after all others.
	if got, want := OrderedPaths(files, nil), []string{"b/a.go", "b/z.go", "a.go", "b/gen/model.pb.go", "go.sum"}; !slices.Equal(got, want) {
		t.Fatalf("tree order = %q, want %q", got, want)
	}
	// A ranked order leads; paths it does not know keep tree order after it, and generated files stay last.
	if got, want := OrderedPaths(files, []string{"go.sum", "a.go", "gone.go"}), []string{"a.go", "b/a.go", "b/z.go", "go.sum", "b/gen/model.pb.go"}; !slices.Equal(got, want) {
		t.Fatalf("ranked order = %q, want %q", got, want)
	}
}

func TestBuildDiffTreeGreysGeneratedFolders(t *testing.T) {
	nodes := BuildDiffTree([]protocol.CheckoutDiffFile{
		{Path: "vendor/x/x.go", Generated: true},
		{Path: "src/a.go"},
		{Path: "src/a.pb.go", Generated: true},
		{Path: "go.sum", Generated: true},
		{Path: "main.go"},
	})
	var names []string
	for _, n := range nodes {
		names = append(names, n.Name)
		if n.Name == "vendor/x" && !n.Generated {
			t.Errorf("a folder of generated files is generated")
		}
		if n.Name == "src" && n.Generated {
			t.Errorf("a folder with a hand-written file is not generated")
		}
	}
	if want := []string{"src", "main.go", "vendor/x", "go.sum"}; !slices.Equal(names, want) {
		t.Fatalf("roots = %q, want %q", names, want)
	}
}

func TestDiffRankFilesAndHash(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "a.go", Status: "modified", Staged: true, Additions: 2},
		{Path: "a.go", Status: "modified", Additions: 3, Deletions: 1},
		{Path: "go.sum", Status: "modified", Additions: 9, Generated: true},
	}
	got := DiffRankFiles(files)
	want := []protocol.CheckoutDiffRankFile{{Path: "a.go", Status: "modified", Additions: 5, Deletions: 1}, {Path: "go.sum", Status: "modified", Additions: 9, Generated: true}}
	if !slices.Equal(got, want) {
		t.Fatalf("DiffRankFiles = %+v, want %+v", got, want)
	}
	reversed := slices.Clone(files)
	slices.Reverse(reversed)
	if DiffOrderHash(files) != DiffOrderHash(reversed) {
		t.Fatal("the hash must not depend on the files' order")
	}
	changed := slices.Clone(files)
	changed[0].Additions++
	if DiffOrderHash(files) == DiffOrderHash(changed) {
		t.Fatal("the hash must change with the stats")
	}
}

func TestDiffOrderIsTheSameForFilesInAnyOrder(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "b/two.go", Status: "modified", Additions: 10, Deletions: 2},
		{Path: "b/two.go", Status: "modified", Additions: 2, Deletions: 1},
		{Path: "a/gen.pb.go", Status: "modified", Additions: 50, Deletions: 0, Generated: true},
		{Path: "a/one.go", Status: "added", Additions: 5, Deletions: 0},
		{Path: "c/three.go", Status: "deleted", Additions: 0, Deletions: 8},
	}
	// Order-independence of DiffOrderHash.
	rev := slices.Clone(files)
	slices.Reverse(rev)
	h1, h2 := DiffOrderHash(files), DiffOrderHash(rev)
	if h1 != h2 || len(h1) != 40 {
		t.Fatalf("DiffOrderHash mismatch: %q vs %q", h1, h2)
	}
	// OrderedPaths places ranked non-generated first, then tree-ordered non-generated, then generated last.
	got := OrderedPaths(files, []string{"a/gen.pb.go", "c/three.go", "missing.go"})
	want := []string{"c/three.go", "a/one.go", "b/two.go", "a/gen.pb.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("OrderedPaths = %v, want %v", got, want)
	}
	// PendingOrder detects identical effective order vs changed order.
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/repo"}})
	app.SelectedWorkspaceID.Set("ws-1")
	scope := app.DiffReview.RankScope()
	app.DiffReview.StoreRanking(scope, h1, []string{"c/three.go"}, false)
	if pending := app.DiffReview.PendingOrder(files); !slices.Equal(pending, []string{"c/three.go"}) {
		t.Fatalf("PendingOrder = %v, want [c/three.go]", pending)
	}
	app.DiffReview.ApplyPending()
	if pending := app.DiffReview.PendingOrder(files); pending != nil {
		t.Fatalf("PendingOrder after apply = %v, want nil", pending)
	}
}
