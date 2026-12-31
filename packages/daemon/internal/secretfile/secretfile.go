//go:build !js

// Package secretfile knows the files that hold passwords, tokens and private keys.
package secretfile

import (
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	extensions = []string{".pem", ".p12", ".pfx", ".key", ".keychain", ".keychain-db"}
	names      = []string{
		".env", ".netrc", ".npmrc", ".pgpass", ".pypirc", ".git-credentials", "credentials.json", "application_default_credentials.json",
		"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa",
	}

	// privateKeyRe matches the head of a private key in PEM, which a certificate or a public key in such a file lacks.
	privateKeyRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	// loginRe matches a password or token in the settings of npm or pip. A reference such as ${NPM_TOKEN} is none.
	loginRe = regexp.MustCompile(`(?im)(?:_authtoken|_auth|password)[ \t]*[=:][ \t]*[^\s$]`)
)

// Named reports whether a file named base, without its folder, is one that keeps secrets. Letters count in either case.
func Named(base string) bool {
	if len(base) > len(".env.") && strings.EqualFold(base[:len(".env.")], ".env.") {
		return true
	}
	for _, name := range names {
		if strings.EqualFold(base, name) {
			return true
		}
	}
	for _, ext := range extensions {
		if len(base) >= len(ext) && strings.EqualFold(base[len(base)-len(ext):], ext) {
			return true
		}
	}
	return false
}

// Holds reports whether the file name, a path with slashes below root, looks like it holds a secret that does not belong into a repository. Unlike Named it leaves out what repositories share on purpose: example settings, certificates without their key, and the settings of a package manager without a login.
func Holds(root, name string) bool {
	base, dir := strings.ToLower(path.Base(name)), strings.ToLower(path.Base(path.Dir(name)))
	if base != "credentials" && base != "credentials.toml" && !Named(base) || base == "credentials" && dir != ".aws" && dir != ".cargo" || base == "credentials.toml" && dir != ".cargo" {
		return false
	}
	file := filepath.Join(root, filepath.FromSlash(name))
	// Git keeps where a link leads, not what is there.
	if fi, err := os.Lstat(file); err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return false
	}
	switch {
	case strings.HasPrefix(base, ".env."):
		return !slices.ContainsFunc(strings.Split(base, "."), func(part string) bool { return part == "example" || part == "sample" || part == "template" })
	case strings.HasSuffix(base, ".pem"), strings.HasSuffix(base, ".key"):
		return contains(file, privateKeyRe)
	case base == ".npmrc", base == ".pypirc":
		return contains(file, loginRe)
	}
	return true
}

// contains reports whether re matches at the start of file, which is where a key or a login stands.
func contains(file string, re *regexp.Regexp) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	head, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	return re.Match(head)
}
