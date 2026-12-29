package state

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/protocol/diffrank"
)

type diffTreeScratch struct {
	dirs      map[string]int
	seen      map[string]int // the nodes of the files by path
	nodes     []*DiffTreeNode
	keyOff    []int
	parentIdx []int
	childCnt  []int
}

var diffTreeScratchPool = sync.Pool{
	New: func() any {
		return &diffTreeScratch{
			dirs: make(map[string]int, 128),
			seen: make(map[string]int, 256),
		}
	},
}

// DiffTreeNode is a folder or a changed file in the diff pane's file tree (t3code DiffFileTree).
type DiffTreeNode struct {
	// Key is unique in the tree: "d:" before a folder's path, "f:" before a file's, so a file and a folder at the same path stay apart.
	Key string
	// Name is what the row shows: a file's base name, or a folder's name with the single-child folders below it joined by "/".
	Name string
	// Path is the folder's or file's path from the checkout root.
	Path string
	Dir  bool
	// Status is a file's diff status; folders have none.
	Status string
	// Additions and Deletions are a file's line counts, those of its staged and its unstaged change together, summed over a folder's files.
	Additions, Deletions int
	// Generated marks a generated file, or a folder holding only generated files, which the tree greys and sorts after its siblings.
	Generated bool
	Children  []*DiffTreeNode
}

// BuildDiffTree arranges changed files into a folder tree: generated entries after the others, then folders before files, each sorted by name, and a chain of folders that each hold only one folder compacted into one row ("internal/ui/workspace"), as t3code's diff file tree shows them.
func BuildDiffTree(files []protocol.CheckoutDiffFile) []*DiffTreeNode {
	if len(files) == 0 {
		return nil
	}
	sc := diffTreeScratchPool.Get().(*diffTreeScratch)
	defer func() {
		clear(sc.dirs)
		clear(sc.seen)
		clear(sc.nodes)
		sc.nodes = sc.nodes[:0]
		sc.keyOff = sc.keyOff[:0]
		sc.parentIdx = sc.parentIdx[:0]
		sc.childCnt = sc.childCnt[:0]
		diffTreeScratchPool.Put(sc)
	}()

	// Allocate nodes in chunks instead of one heap allocation per file and directory.
	nodeSlab := make([]DiffTreeNode, 0, len(files)+len(files)/2+2)
	allocNode := func(n DiffTreeNode, parent int) (int, *DiffTreeNode) {
		if len(nodeSlab) == cap(nodeSlab) {
			nodeSlab = make([]DiffTreeNode, 0, cap(nodeSlab))
		}
		nodeSlab = append(nodeSlab, n)
		ptr := &nodeSlab[len(nodeSlab)-1]
		idx := len(sc.nodes)
		sc.nodes = append(sc.nodes, ptr)
		sc.parentIdx = append(sc.parentIdx, parent)
		sc.childCnt = append(sc.childCnt, 0)
		if parent >= 0 {
			sc.childCnt[parent]++
		}
		return idx, ptr
	}
	// Pack all "d:" + p and "f:" + p keys into one contiguous string slab.
	var keyBuf strings.Builder
	keyEst := 0
	for i := range files {
		keyEst += len(files[i].Path) + 4
	}
	keyBuf.Grow(keyEst + keyEst/2)

	rootIdx, root := allocNode(DiffTreeNode{Dir: true}, -1)
	sc.keyOff = append(sc.keyOff, 0)
	dirs := sc.dirs
	dirs[""] = rootIdx
	var dirOf func(p string) int
	dirOf = func(p string) int {
		if idx, ok := dirs[p]; ok {
			return idx
		}
		parent, name := path.Split(p)
		upIdx := dirOf(strings.TrimSuffix(parent, "/"))
		idx, _ := allocNode(DiffTreeNode{Name: name, Path: p, Dir: true}, upIdx)
		sc.keyOff = append(sc.keyOff, keyBuf.Len())
		keyBuf.WriteString("d:")
		keyBuf.WriteString(p)
		dirs[p] = idx
		return idx
	}
	seen := sc.seen
	for i := range files {
		f := &files[i]
		p := strings.Trim(f.Path, "/")
		if p == "" {
			continue
		}
		if at, dup := seen[p]; dup {
			sc.nodes[at].Additions += f.Additions
			sc.nodes[at].Deletions += f.Deletions
			continue
		}
		parent, name := path.Split(p)
		dirIdx := dirOf(strings.TrimSuffix(parent, "/"))
		seen[p], _ = allocNode(DiffTreeNode{Name: name, Path: p, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Generated: f.Generated}, dirIdx)
		sc.keyOff = append(sc.keyOff, keyBuf.Len())
		keyBuf.WriteString("f:")
		keyBuf.WriteString(p)
	}
	allKeys := keyBuf.String()
	sc.keyOff = append(sc.keyOff, len(allKeys))
	// Assign packed keys and carve every directory's Children slice from one contiguous slab.
	totalChildren := len(sc.nodes) - 1
	childSlab := make([]*DiffTreeNode, totalChildren)
	off := 0
	for i, n := range sc.nodes {
		if i > 0 {
			n.Key = allKeys[sc.keyOff[i]:sc.keyOff[i+1]]
		}
		if c := sc.childCnt[i]; c > 0 {
			n.Children = childSlab[off : off : off+c]
			off += c
		}
	}
	for i := 1; i < len(sc.nodes); i++ {
		p := sc.nodes[sc.parentIdx[i]]
		p.Children = append(p.Children, sc.nodes[i])
	}
	var finish func(n *DiffTreeNode)
	finish = func(n *DiffTreeNode) {
		n.Generated = n.Dir && len(n.Children) > 0
		for _, c := range n.Children {
			if c.Dir {
				finish(c)
				// A folder whose only child is a folder becomes one row named by both.
				for len(c.Children) == 1 && c.Children[0].Dir {
					only := c.Children[0]
					c.Name += "/" + only.Name
					c.Key, c.Path, c.Children = only.Key, only.Path, only.Children
				}
				n.Additions += c.Additions
				n.Deletions += c.Deletions
			} else {
				n.Additions += c.Additions
				n.Deletions += c.Deletions
			}
			n.Generated = n.Generated && c.Generated
		}
		if len(n.Children) > 1 {
			slices.SortStableFunc(n.Children, func(a, b *DiffTreeNode) int {
				if a.Generated != b.Generated {
					if b.Generated {
						return -1
					}
					return 1
				}
				if a.Dir != b.Dir {
					if a.Dir {
						return -1
					}
					return 1
				}
				if c := compareFoldASCII(a.Name, b.Name); c != 0 {
					return c
				}
				return cmp.Compare(a.Name, b.Name)
			})
		}
	}
	finish(root)
	return root.Children
}

// compareFoldASCII compares a and b case-insensitively like strings.Compare(strings.ToLower(a), strings.ToLower(b)), with zero allocations for ASCII strings.
func compareFoldASCII(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		ca, cb := a[i], b[i]
		if ca >= 0x80 || cb >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
	}
	for i := n; i < len(a); i++ {
		if a[i] >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
	}
	for i := n; i < len(b); i++ {
		if b[i] >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

// DiffTreeFiles lists the tree's files in the order the tree shows them, which is the order the pane stacks their diffs in.
func DiffTreeFiles(nodes []*DiffTreeNode) []string {
	var count int
	var countWalk func(ns []*DiffTreeNode)
	countWalk = func(ns []*DiffTreeNode) {
		for _, n := range ns {
			if n.Dir {
				countWalk(n.Children)
			} else {
				count++
			}
		}
	}
	countWalk(nodes)
	if count == 0 {
		return nil
	}
	out := make([]string, 0, count)
	var walk func(ns []*DiffTreeNode)
	walk = func(ns []*DiffTreeNode) {
		for _, n := range ns {
			if n.Dir {
				walk(n.Children)
			} else {
				out = append(out, n.Path)
			}
		}
	}
	walk(nodes)
	return out
}

// IsTestPath reports whether a changed file is a test the diff pane's Hide tests toggle leaves out (diffrank.IsTestPath, which the daemon's file ordering pairs tests with their sources by).
func IsTestPath(p string) bool { return diffrank.IsTestPath(p) }
