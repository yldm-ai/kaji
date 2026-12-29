package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOwnFileIsTheOpenDatabaseByAnyName(t *testing.T) {
	home := t.TempDir()
	other := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(other, []byte("a: b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	database := filepath.Join(home, "kaji.db")
	own := []string{database, database + "-wal", database + "-shm"}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(database, link); err == nil {
		own = append(own, link)
	}
	for _, path := range own {
		if !OwnFile(path) {
			t.Errorf("%s is not taken for the database", path)
		}
		if _, err := ReadFile(path); !errors.Is(err, ErrOwnFile) {
			t.Errorf("reading %s = %v, want it refused", path, err)
		}
	}
	for _, path := range []string{other, home, filepath.Join(home, "missing")} {
		if OwnFile(path) {
			t.Errorf("%s is taken for the database", path)
		}
	}
	if b, err := ReadFile(other); err != nil || string(b) != "a: b\n" {
		t.Errorf("reading the settings = %q, %v", b, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if OwnFile(database) {
		t.Error("the database of a closed store is still refused")
	}
}

func TestOwnFileMatcherTracksOpenAndClose(t *testing.T) {
	home := t.TempDir()
	other := filepath.Join(home, "other.txt")
	if err := os.WriteFile(other, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Matcher created before any store opens must refresh once a store opens.
	m := NewOwnFileMatcher()
	if m.Match(other) {
		t.Fatalf("matched unrelated file before open")
	}

	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	database := filepath.Join(home, "kaji.db")
	own := []string{database, database + "-wal", database + "-shm"}
	link := filepath.Join(t.TempDir(), "db-link")
	if err := os.Symlink(database, link); err == nil {
		own = append(own, link)
	}
	for _, path := range own {
		if !m.Match(path) {
			t.Errorf("matcher missed %s after store open", path)
		}
	}
	if m.Match(other) {
		t.Errorf("matcher falsely matched %s", other)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if m.Match(database) {
		t.Errorf("matcher still matched %s after store close", database)
	}
}
