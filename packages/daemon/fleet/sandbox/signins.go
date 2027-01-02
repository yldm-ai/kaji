//go:build !js

package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// SignIns lists the files and variables in which an agent keeps a sign-in to a subscription on this host: Claude Code, Codex, the Google account of Gemini and Antigravity, Grok, and OpenCode. A key or token of EveryAPI is none: it is made for the one node, and revoked with it. Keychains are not read, as only macOS has them, which no cloud node runs.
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
	var antigravityDirs []string
	if home != "" {
		antigravityDirs = append(antigravityDirs, filepath.Join(home, ".gemini"))
		antigravityDirs = append(antigravityDirs, glob(home, ".antigravity*")...)
	}
	if envDir := strings.TrimSpace(os.Getenv("ANTIGRAVITY_GEMINI_DIR")); envDir != "" {
		antigravityDirs = append(antigravityDirs, envDir)
	}
	seenDir := make(map[string]struct{}, len(antigravityDirs))
	for _, dir := range antigravityDirs {
		if dir == "" {
			continue
		}
		clean := filepath.Clean(dir)
		if _, dup := seenDir[clean]; dup {
			continue
		}
		seenDir[clean] = struct{}{}
		creds := filepath.Join(dir, "oauth_creds.json")
		if doc := read(dir, creds); filled(doc["refresh_token"]) {
			found = append(found, creds)
		}
		// Without a desktop agy has no keyring and keeps its Google account in a file, which it deletes on signing out. A name with something after it is another account or kind of sign-in.
		matches, _ := filepath.Glob(filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token*"))
		for _, tokenFile := range matches {
			info, err := os.Stat(tokenFile)
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				continue
			}
			if raw, err := os.ReadFile(tokenFile); err == nil && strings.TrimSpace(string(raw)) != "" {
				found = append(found, tokenFile)
			}
		}
	}
	for _, dir := range append(glob(home, ".grok*"), os.Getenv("GROK_HOME")) {
		file := filepath.Join(dir, "auth.json")
		for _, entry := range read(dir, file) {
			var account struct {
				Key  string `json:"key"`
				Mode string `json:"auth_mode"`
			}
			if json.Unmarshal(entry, &account) == nil && account.Key != "" && account.Mode != "api_key" && !slices.Contains(found, file) {
				found = append(found, file)
			}
		}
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
	paths, _ := filepath.Glob(filepath.Join(home, pattern))
	return paths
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
