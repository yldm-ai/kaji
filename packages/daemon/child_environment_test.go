package daemon

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ownPrograms are the files and packages that may hand the whole environment of the daemon on: they start Kaji itself or build it, or take only named variables out of it. Everything else starts from childenv.Environ, which leaves out the password that opens the daemon.
var ownPrograms = []string{"internal/childenv/", "release/", "system/service/desktop_session.go", "agents/hostbrowser/run.go", "agents/providers/everyapi_exec_unix.go"}

func TestProgramsDoNotGetThePasswordOfTheDaemon(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		if slices.ContainsFunc(ownPrograms, func(own string) bool { return strings.HasPrefix(filepath.ToSlash(path), own) }) {
			return nil
		}
		code, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(code), "os.Environ()") {
			t.Errorf("packages/daemon/%s passes os.Environ() on, and with it KAJI_PASSWORD: use childenv.Environ()", filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
