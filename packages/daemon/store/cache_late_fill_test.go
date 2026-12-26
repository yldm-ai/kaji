//go:build !js

package store

import "testing"

func TestLateSubagentReadKeepsTheNewerSequence(t *testing.T) {
	c := newStoreCache()
	_, _, gen := c.getSubagentMaxSeq("se-1", "sub")
	c.setSubagentMaxSeq("se-1", "sub", 5)
	c.cacheSubagentMaxSeqRead(gen, "se-1", "sub", 4)
	if seq, ok, _ := c.getSubagentMaxSeq("se-1", "sub"); !ok || seq != 5 {
		t.Fatalf("sequence after a late read: %d %v", seq, ok)
	}
	_, _, gen = c.getSubagentMaxSeq("se-1", "other")
	c.deleteSubagentParent("se-1")
	c.cacheSubagentMaxSeqRead(gen, "se-1", "other", 4)
	if seq, ok, _ := c.getSubagentMaxSeq("se-1", "other"); ok {
		t.Fatalf("sequence of deleted rows is back: %d", seq)
	}
}
