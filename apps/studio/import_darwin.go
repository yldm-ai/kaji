//go:build !ios

package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"tailscale.com/atomicfile"
)

// Kaji held the 3D world until version 0.2.1, so what a user had there lies in the storage of Kaji.
func importFromKaji() {
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	if err = importStorage(filepath.Join(dir, "dev.yldm.kaji"), filepath.Join(dir, core.App().ID)); err != nil {
		log.Printf("studio: what Kaji kept of the world could not be taken over: %v", err)
	}
}

// importStorage gives an app that has never run the entries of another one. It copies the files as NSGo keeps them: storage.json, an object of strings, and storage.log, the changes since. An app that has a storage already keeps it untouched.
func importStorage(from, to string) error {
	target := filepath.Join(to, "storage.json")
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		return err
	}
	data, err := os.ReadFile(filepath.Join(from, "storage.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	entries := map[string]string{}
	if err = json.Unmarshal(data, &entries); err != nil {
		return err
	}
	changes, err := os.ReadFile(filepath.Join(from, "storage.log"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for line := range strings.Lines(string(changes)) {
		var change []string
		if json.Unmarshal([]byte(line), &change) != nil || len(change) == 0 {
			break
		}
		switch {
		case change[0] == "set" && len(change) == 3:
			entries[change[1]] = change[2]
		case change[0] == "remove" && len(change) == 2:
			delete(entries, change[1])
		case change[0] == "clear":
			clear(entries)
		}
	}
	for key := range entries {
		if !imported(key) {
			delete(entries, key)
		}
	}
	if data, err = json.Marshal(entries); err != nil {
		return err
	}
	if err = os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	// Half a file, as a full disk leaves it, would count as a storage that the app has already.
	return atomicfile.WriteFile(target, data, 0o600)
}

// imported leaves out what belongs to one app: NSGo's own entries, the state of its daemon and window, and paired computers, whose credentials are in the keychain under the ID of Kaji.
func imported(key string) bool {
	switch key {
	case "kaji.windowState", "kaji.remoteHosts", "kaji.lastHost", "kaji.lastTailnetHost", "kaji.composerDrafts":
		return false
	}
	return strings.HasPrefix(key, "kaji.") && !strings.HasPrefix(key, "kaji.daemon.")
}
