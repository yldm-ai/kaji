//go:build !js

package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkSkills_ReadManagedManifestCold(b *testing.B) {
	dir := b.TempDir()
	want := make(map[string]string, 30)
	for i := range 30 {
		want[fmt.Sprintf("sub/dir/file-%02d.md", i)] = fmt.Sprintf("%064x", i+1)
	}
	var raw string
	raw = "{\n  \"version\": 1,\n  \"files\": {\n"
	i := 0
	for k, v := range want {
		if i > 0 {
			raw += ",\n"
		}
		raw += fmt.Sprintf("    %q: %q", k, v)
		i++
	}
	raw += "\n  }\n}\n"
	manifestPath := filepath.Join(dir, managedManifestName)
	if err := os.WriteFile(manifestPath, []byte(raw), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		installedCacheMu.Lock()
		delete(managedManifestCache, manifestPath)
		installedCacheMu.Unlock()
		m := readManagedManifest(dir)
		if m == nil || len(m.Files) != 30 {
			b.Fatalf("readManagedManifest = %+v", m)
		}
	}
}

func BenchmarkSkills_AssertInsideSkill(b *testing.B) {
	dir := b.TempDir()
	rels := make([]string, 25)
	for i := range rels {
		rels[i] = fmt.Sprintf("nested/sub/path/file-%02d.md", i)
		full := filepath.Join(dir, filepath.FromSlash(rels[i]))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("ok"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := assertInsideSkill(dir, rels); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSkills_LoadRepoSkillsCold(b *testing.B) {
	dir := b.TempDir()
	m := &Manager{stateDir: dir, repoSkillsPath: filepath.Join(dir, repositorySkillsFileName)}
	list := make([]protocol.RepositorySkill, 20)
	for i := range list {
		list[i] = protocol.RepositorySkill{
			Name:        fmt.Sprintf("skill-%02d", i),
			Repository:  "owner/repo",
			Path:        fmt.Sprintf("skills/skill-%02d", i),
			Ref:         "main",
			Commit:      fmt.Sprintf("%040x", i+1),
			Description: "A benchmark repository skill description",
		}
	}
	if err := m.storeRepositorySkills(list); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.repoSkillsCached = false
		got, err := m.loadRepositorySkills()
		if err != nil || len(got) != 20 {
			b.Fatalf("loadRepositorySkills = %d, %v", len(got), err)
		}
	}
}
