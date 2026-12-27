//go:build !ios

package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestImportStorage(t *testing.T) {
	read := func(dir string) map[string]string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, "storage.json"))
		if err != nil {
			t.Fatal(err)
		}
		entries := map[string]string{}
		if err = json.Unmarshal(data, &entries); err != nil {
			t.Fatal(err)
		}
		return entries
	}
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "studio")
	if err := importStorage(from, to); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(to); !os.IsNotExist(err) {
		t.Fatalf("a computer without Kaji got a storage: %v", err)
	}
	write(from, "storage.json", `{"kaji.sky.stars":"[1]","kaji.appearance":"dark","kaji.daemon.keep":"x","kaji.windowState":"x","kaji.remoteHosts":"x","\u0000nsgo.updater\u0000checked":"x","kaji.gone":"x"}`)
	write(from, "storage.log", `["set","kaji.sky.stars","[1,2]"]`+"\n"+`["remove","kaji.gone"]`+"\n"+`["set","kaji.appea`)
	if err := importStorage(from, to); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"kaji.sky.stars": "[1,2]", "kaji.appearance": "dark"}
	if got := read(to); !maps.Equal(got, want) {
		t.Fatalf("took over %v, want %v", got, want)
	}
	write(from, "storage.json", `{"kaji.sky.stars":"[]"}`)
	if err := importStorage(from, to); err != nil {
		t.Fatal(err)
	}
	if got := read(to); !maps.Equal(got, want) {
		t.Fatalf("a second start replaced the storage with %v", got)
	}
}
