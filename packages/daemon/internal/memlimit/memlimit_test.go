package memlimit

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRoomAndLimit(t *testing.T) {
	const gb = 1 << 30
	for name, c := range map[string]struct {
		self  string
		files map[string]string
		limit uint64
		room  uint64
	}{
		"no limit":       {"0::/system.slice/kaji.service\n", map[string]string{"system.slice/kaji.service/memory.high": "max\n", "system.slice/kaji.service/memory.max": "max\n", "system.slice/kaji.service/memory.current": "5\n"}, None, None},
		"high is lower":  {"0::/system.slice/kaji.service\n", map[string]string{"system.slice/kaji.service/memory.high": "8589934592\n", "system.slice/kaji.service/memory.max": "15032385536\n", "system.slice/kaji.service/memory.current": "1073741824\n"}, 8 * gb, 7 * gb},
		"only max":       {"0::/a\n", map[string]string{"a/memory.high": "max\n", "a/memory.max": "2147483648\n", "a/memory.current": "1073741824\n"}, 2 * gb, gb},
		"parent":         {"0::/a/b\n", map[string]string{"a/memory.max": "3221225472\n", "a/memory.current": "2147483648\n", "a/b/memory.max": "8589934592\n", "a/b/memory.current": "0\n"}, 3 * gb, gb},
		"cache of files": {"0::/a\n", map[string]string{"a/memory.max": "4294967296\n", "a/memory.current": "4294967296\n", "a/memory.stat": "anon 0\nfile 3221225472\nshmem 1073741824\ninactive_file 1073741824\nactive_file 536870912\nslab_reclaimable 536870912\n"}, 4 * gb, 2 * gb},
		"over the limit": {"0::/a\n", map[string]string{"a/memory.high": "1073741824\n", "a/memory.current": "2147483648\n"}, gb, 0},
		"a container":    {"0::/\n", map[string]string{"memory.max": "2147483648\n", "memory.current": "1073741824\n"}, 2 * gb, gb},
		"version 1":      {"4:memory:/a\n1:name=systemd:/a\n", map[string]string{"a/memory.max": "1\n"}, None, None},
	} {
		root := t.TempDir()
		for file, content := range c.files {
			path := filepath.Join(root, file)
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
				t.Fatal(err)
			}
		}
		self := filepath.Join(t.TempDir(), "cgroup")
		if err := os.WriteFile(self, []byte(c.self), 0o600); err != nil {
			t.Fatal(err)
		}
		if limit, room := Of(self, root); limit != c.limit || room != c.room {
			t.Errorf("%s: %d of %d, want %d of %d", name, room, limit, c.room, c.limit)
		}
	}
	if limit, room := Of(filepath.Join(t.TempDir(), "none"), "/sys/fs/cgroup"); limit != None || room != None {
		t.Errorf("a system without cgroups: %d of %d", room, limit)
	}
}
