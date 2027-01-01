//go:build !js

package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// SignIns lists the files and variables in which an agent keeps a sign-in to a subscription on this host: Claude Code, Codex, the Google account of Gemini and Antigravity, and OpenCode. A key or token of EveryAPI is none: it is made for the one node, and revoked with it. Keychains are not read, as only macOS has them, which no cloud node runs.
func SignIns(home string) []string {
	var found []string
	for _, dir := range append(glob(home, ".claude*"), os.Getenv("CLAUDE_CONFIG_DIR")) {
		file := filepath.Join(dir, ".credentials.json")
		if doc := read(dir, file); filled(doc["claudeAiOauth"]) {
			found = append(found, file)
		}
	}
	for _, dir := range append(glob(home, ".codex*"), os.Getenv("CODEX_HOME")) {
		file := filepath.Join(dir, "auth.json")
		if doc := read(dir, file); filled(doc["tokens"]) {
			found = append(found, file)
		}
	}
	gemini := filepath.Join(home, ".gemini", "oauth_creds.json")
	if doc := read(home, gemini); filled(doc["refresh_token"]) {
		found = append(found, gemini)
	}
	opencode := filepath.Join(home, ".local", "share", "opencode", "auth.json")
	for _, entry := range read(home, opencode) {
		var account struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(entry, &account) == nil && account.Type == "oauth" {
			found = append(found, opencode)
			break
		}
	}
	if os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "" {
		found = append(found, "$CLAUDE_CODE_OAUTH_TOKEN")
	}
	return found
}

func glob(home, pattern string) []string {
	if home == "" {
		return nil
	}
	dirs, _ := filepath.Glob(filepath.Join(home, pattern))
	return dirs
}

// read returns the fields of a JSON file, none when dir is empty or the file cannot be read.
func read(dir, file string) map[string]json.RawMessage {
	var doc map[string]json.RawMessage
	if dir == "" {
		return nil
	}
	if raw, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(raw, &doc)
	}
	return doc
}

// filled reports whether a field holds something.
func filled(v json.RawMessage) bool {
	s := strings.TrimSpace(string(v))
	return s != "" && s != "null" && s != "{}" && s != `""`
}
