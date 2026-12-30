package devrelease

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// numberedTests are the test files that were named after the round of work that added them before the check below.
const numberedTests = "testdata/numbered_tests.txt"

// TestFilesAreNamedAfterWhatTheyTest reads the names of all test files of the repository. It lies in this package because a rollout runs its tests again when any file changed (wholeTreeTestPkgs). There the clients are not checked out, and only a full checkout looks at them.
func TestFilesAreNamedAfterWhatTheyTest(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	data, err := os.ReadFile(numberedTests)
	if err != nil {
		t.Fatal(err)
	}
	known := strings.Fields(string(data))
	numbered := regexp.MustCompile(`pass[-_]?[0-9]+`)
	var found []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") || !numbered.MatchString(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		found = append(found, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range found {
		if !slices.Contains(known, name) {
			t.Errorf("%s is named after a round of work, so nobody finds it from the code it tests. Put its tests into the test file of what they check (pull_requests.go has pull_requests_test.go), its benchmarks into perf_bench_test.go of the package, and leave the number out of the names of the functions too. Do not add it to %s: that list only gets shorter.", name, numberedTests)
		}
	}
	for _, name := range known {
		if slices.Contains(found, name) {
			continue
		}
		// apps/internal/ui/x_test.go lies in the part apps/internal, which a rollout does not check out.
		part := strings.Join(strings.SplitN(name, "/", 3)[:2], "/")
		if _, err := os.Stat(filepath.Join(root, part)); err == nil {
			t.Errorf("%s is gone, so take its line out of %s", name, numberedTests)
		}
	}
}
