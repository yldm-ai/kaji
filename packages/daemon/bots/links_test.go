package bots

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// linkedFolder is a folder of a bot or a group beside one that belongs to somebody else.
func linkedFolder(t *testing.T) (dir, outside string) {
	t.Helper()
	dir, outside = t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.md"), []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, outside
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip(err)
		}
		t.Fatal(err)
	}
}

func untouched(t *testing.T, outside string) {
	t.Helper()
	entries, _ := os.ReadDir(outside)
	text, _ := os.ReadFile(filepath.Join(outside, "secret.md"))
	if len(entries) != 1 || string(text) != "theirs" {
		t.Errorf("the folder outside now holds %v and %q", entries, text)
	}
}

func refusedLink(t *testing.T, what string, err error, link string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "is a link that leads out of") || !strings.Contains(err.Error(), filepath.Base(link)) {
		t.Errorf("%s: %v", what, err)
	}
}

func TestGroupFilesBehindLinks(t *testing.T) {
	dir, outside := linkedFolder(t)
	secret := filepath.Join(outside, "secret.md")
	link(t, secret, filepath.Join(dir, "a.md"))
	link(t, secret, filepath.Join(dir, groupMemoryFileName))
	if err := os.WriteFile(filepath.Join(dir, "own.md"), []byte("ours"), 0o644); err != nil {
		t.Fatal(err)
	}
	link(t, filepath.Join(dir, "own.md"), filepath.Join(dir, "same.md"))

	snap := readGroupMemorySnapshot(protocol.BotGroup{ID: "g", Dir: dir})
	got := map[string]string{}
	for _, f := range snap.Files {
		got[f.Name] = f.Content
		if f.Name == "a.md" && f.SizeBytes != 0 {
			t.Errorf("the list tells the size %d of the file outside", f.SizeBytes)
		}
	}
	// The one that leads out stays in the list, without what is in it.
	if len(got) != 3 || got["a.md"] != "" || got["own.md"] != "ours" || got["same.md"] != "ours" {
		t.Errorf("files = %q", got)
	}
	if snap.SharedMemory != "" {
		t.Errorf("shared memory = %q", snap.SharedMemory)
	}
}

func TestGroupBriefReplacesALink(t *testing.T) {
	dir, outside := linkedFolder(t)
	link(t, filepath.Join(outside, "secret.md"), filepath.Join(dir, groupMetaFileName))
	(&Service{}).ensureGroupWorkspace(protocol.BotGroup{ID: "g", Name: "Team", Dir: dir}, nil)
	untouched(t, outside)
	if b, err := os.ReadFile(filepath.Join(dir, groupMetaFileName)); err != nil || !strings.HasPrefix(string(b), "# Team") {
		t.Errorf("%q, %v", b, err)
	}
}

func TestBotFoldersThatLeadOut(t *testing.T) {
	dir, outside := linkedFolder(t)
	memory, skills := filepath.Join(dir, "memory"), filepath.Join(dir, "skills")
	link(t, outside, memory)
	link(t, outside, skills)

	_, err := WriteMemoryTopic(dir, "topic", "text")
	refusedLink(t, "write a topic", err, memory)
	_, err = WriteMemoryTopic(dir, "secret", "")
	refusedLink(t, "delete a topic", err, memory)
	_, err = WriteSkill(dir, "brewing", "text")
	refusedLink(t, "write a skill", err, skills)
	_, err = WriteSkill(dir, "secret.md", "")
	refusedLink(t, "delete a skill", err, skills)
	untouched(t, outside)

	snap, err := ReadMemorySnapshot("b", dir)
	if err != nil || len(snap.Topics) != 0 {
		t.Errorf("topics = %v, %v", snap.Topics, err)
	}

	if err := os.Remove(skills); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(skills, 0o700); err != nil {
		t.Fatal(err)
	}
	brewing := filepath.Join(skills, "brewing")
	link(t, outside, brewing)
	_, err = WriteSkill(dir, "brewing", "text")
	refusedLink(t, "write a skill behind a link", err, brewing)
	if _, err := WriteSkill(dir, "brewing", ""); err != nil {
		t.Errorf("delete a skill that is a link: %v", err)
	}
	if _, err := os.Lstat(brewing); !os.IsNotExist(err) {
		t.Errorf("the link is still there: %v", err)
	}
	untouched(t, outside)
}

func TestBotMemoryThatLeadsOut(t *testing.T) {
	dir, outside := linkedFolder(t)
	file := filepath.Join(dir, memoryFileName)
	link(t, filepath.Join(outside, "secret.md"), file)
	_, err := ReadMemorySnapshot("b", dir)
	refusedLink(t, "read", err, file)
	_, err = WriteMemory(dir, "new", true)
	refusedLink(t, "write", err, file)
	untouched(t, outside)
}

func TestBotFoldersThatAreLinksInside(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"notes", "abilities"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link(t, filepath.Join(dir, "notes"), filepath.Join(dir, "memory"))
	link(t, "abilities", filepath.Join(dir, "skills"))
	if _, err := WriteMemoryTopic(dir, "topic", "text"); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteSkill(dir, "brewing", "how"); err != nil {
		t.Fatal(err)
	}
	snap, err := ReadMemorySnapshot("b", dir)
	if err != nil || len(snap.Topics) != 1 || snap.Topics[0].Content != "text" || len(snap.Skills) != 1 || snap.Skills[0].Content != "how" {
		t.Errorf("%+v, %v", snap, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "notes", "topic.md")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*", ".tmp-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
