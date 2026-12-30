//go:build unix && !ios && !android

package ports

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A list that was cut off is not the list of a computer with fewer ports, or none.
func TestScanTellsWhenItDidNotFinish(t *testing.T) {
	for name, script := range map[string]string{
		"nothing listed yet": "#!/bin/sh\nexec /bin/sleep 30\n",
		"some listed":        "#!/bin/sh\nprintf 'p1\\ncserver\\nn127.0.0.1:4000\\n'\nexec /bin/sleep 30\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			if found, err := Scan(ctx, nil); !errors.Is(err, context.DeadlineExceeded) || len(found) > 0 {
				t.Errorf("got %v, %v; want the time limit as the error", found, err)
			}
		})
	}
}

// The folders of the programs come from a second call. Without them the ports would seem to belong to no workspace.
func TestScanTellsWhenItDidNotReadTheFolders(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in *cwd*) exec /bin/sleep 30;; esac\nprintf 'p1\\ncserver\\nn127.0.0.1:4000\\n'\n"
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if found, err := Scan(ctx, []WorkspaceHint{{ID: "ws", Cwd: dir}}); !errors.Is(err, context.DeadlineExceeded) || len(found) > 0 {
		t.Errorf("got %v, %v; want the time limit as the error", found, err)
	}
}

func TestScanWithoutAnyListener(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if found, err := Scan(context.Background(), nil); err != nil || len(found) > 0 {
		t.Errorf("got %v, %v; want no port and no error", found, err)
	}
}
