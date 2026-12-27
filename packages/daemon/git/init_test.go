package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInit(t *testing.T) {
	s := NewService()
	ctx := context.Background()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	writeFolderFile(t, dir, "a.txt", "one\n")
	if err := s.Init(ctx, dir); err != nil {
		t.Fatal(err)
	}
	st, err := s.ReadStatus(ctx, dir, "")
	if err != nil || !st.IsGitRepo || st.Branch != "main" || st.HeadSHA != "" || st.ChangedFiles != 1 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if err := s.Init(ctx, dir); err != nil {
		t.Fatalf("a second time: %v", err)
	}
	below := filepath.Join(dir, "below")
	if err := os.Mkdir(below, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Init(ctx, below); err == nil || !strings.Contains(err.Error(), "already inside") {
		t.Fatalf("below a repository: %v", err)
	}
	if err := s.Init(ctx, "relative"); err == nil {
		t.Fatal("a relative path was taken")
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, around := range []string{home, filepath.Dir(home)} {
		if err := s.Init(ctx, around); err == nil || !strings.Contains(err.Error(), "home folder") {
			t.Fatalf("%s: %v", around, err)
		}
		if _, err := os.Stat(filepath.Join(around, ".git")); err == nil {
			t.Fatalf("%s became a repository", around)
		}
	}

	config := filepath.Join(t.TempDir(), "config")
	writeFolderFile(t, filepath.Dir(config), "config", "[init]\n\tdefaultBranch = trunk\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	named := t.TempDir()
	if err := s.Init(ctx, named); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(ctx, named, ""); st.Branch != "trunk" {
		t.Fatalf("branch = %q, not the one the user set", st.Branch)
	}
}
