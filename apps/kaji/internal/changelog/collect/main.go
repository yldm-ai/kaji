// Command collect moves the news in changelog.d into the newest section of CHANGELOG.md. It takes the folder of the changelog.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: collect <folder of CHANGELOG.md>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string) error {
	fsys := os.DirFS(dir)
	names, err := changelog.Fragments(fsys)
	if err != nil || len(names) == 0 {
		return err
	}
	doc, err := changelog.Collect(fsys)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte(doc), 0o644); err != nil {
		return err
	}
	for _, name := range names {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	fmt.Printf("moved %d files into CHANGELOG.md\n", len(names))
	return nil
}
