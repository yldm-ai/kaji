//go:build !js

package secretfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHolds(t *testing.T) {
	key, cert := "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n", "-----BEGIN CERTIFICATE-----\nabc\n"
	for name, c := range map[string]struct {
		body string
		want bool
	}{
		".env":                     {"A=1\n", true},
		"api/.env.production":      {"A=1\n", true},
		".ENV.local":               {"A=1\n", true},
		".env.example":             {"A=1\n", false},
		".env.sample":              {"A=1\n", false},
		".env.production.template": {"A=1\n", false},
		".envrc":                   {"use flake\n", false},
		"empty/.env":               {"", false},
		"id_rsa":                   {key, true},
		"id_rsa.pub":               {"ssh-rsa abc\n", false},
		"tls/server.pem":           {key, true},
		"tls/both.pem":             {cert + key, true},
		"tls/ca.pem":               {cert, false},
		"server.key":               {key, true},
		"slides.key":               {"PK\x03\x04", false},
		"store.p12":                {"\x30\x82", true},
		"credentials.json":         {"{}", true},
		".aws/credentials":         {"[default]\n", true},
		".cargo/credentials.toml":  {"[registry]\n", true},
		"docs/credentials":         {"how to\n", false},
		".npmrc":                   {"save-exact=true\n//registry.npmjs.org/:_authToken=${NPM_TOKEN}\n", false},
		"web/.npmrc":               {"//registry.npmjs.org/:_authToken=npm_abc\n", true},
		"main.go":                  {"package main\n", false},
	} {
		root := t.TempDir()
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := Holds(root, name); got != c.want {
			t.Errorf("Holds(%q) = %v", name, got)
		}
	}
	root := t.TempDir()
	if err := os.Symlink("/shared/.env", filepath.Join(root, ".env")); err == nil && Holds(root, ".env") {
		t.Error("a link counts as a secret")
	}
}
