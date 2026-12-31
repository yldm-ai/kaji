//go:build !js

package cmdutil

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// pairedLinksFile keeps, in the Kaji home, what a daemon gave the CLI for each pairing link that --host or $KAJI_HOST named. A link works once, so without it the next command with the same link would be refused.
const pairedLinksFile = "paired-links.json"

// pairedLinkKey names a link by the digest of its invitation, which is worth nothing any more once it was used.
func pairedLinkKey(invitation string) string {
	sum := sha256.Sum256([]byte(invitation))
	return hex.EncodeToString(sum[:16])
}

func readPairedLinks() (path string, links map[string]string, err error) {
	home, err := config.ResolveHomeDir(FlagHome)
	if err != nil {
		return "", nil, err
	}
	path, links = filepath.Join(home, pairedLinksFile), map[string]string{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, links, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &links)
	}
	return path, links, err
}

// pairedLinkCredential returns the credential that was issued for invitation, or "" while the link is unused.
func pairedLinkCredential(invitation string) string {
	_, links, err := readPairedLinks()
	if err != nil {
		return ""
	}
	return links[pairedLinkKey(invitation)]
}

// keepIssued saves the credential that a daemon issued for invitation. When that fails the command goes on, but the link is spent.
func keepIssued(invitation, credential string) {
	path, links, err := readPairedLinks()
	if err == nil {
		links[pairedLinkKey(invitation)] = credential
		err = writePairedLinks(path, links)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "The credential of this device could not be saved, so the pairing link will not work again: %v\n", err)
	}
}

func writePairedLinks(path string, links map[string]string) error {
	data, err := json.MarshalIndent(links, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(path, data, 0o600)
}
