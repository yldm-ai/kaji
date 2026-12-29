//go:build linux

package resources

import (
	"os"
	"path/filepath"
	"testing"
)

// The module of ZFS can be loaded long after the daemon started, for example with the first pool of a server.
func TestARCAppearsLater(t *testing.T) {
	before := arcStats
	arcStats = filepath.Join(t.TempDir(), "arcstats")
	t.Cleanup(func() { arcStats = before })
	if got := reclaimableARC(); got != 0 {
		t.Fatalf("without ZFS %d bytes can be reclaimed", got)
	}
	if err := os.WriteFile(arcStats, []byte("name type data\nsize 4 3000\nc_min 4 1000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := reclaimableARC(); got != 2000 {
		t.Fatalf("reclaimable = %d, want 2000", got)
	}
}
