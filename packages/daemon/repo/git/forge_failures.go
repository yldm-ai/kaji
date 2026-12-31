//go:build !js

package git

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// forgeOfCLI is the forge whose command line bin is. Gitea and the forges that came from it share tea.
func forgeOfCLI(bin string) string {
	for _, def := range protocol.ForgeDefinitions {
		if def.CLI == bin {
			return def.ID
		}
	}
	return ""
}

func forgeCLIMissing(bin string) error {
	return &protocol.CheckoutError{Code: protocol.CheckoutErrForgeCLIMissing, Message: bin + " CLI not found on PATH", Forge: forgeOfCLI(bin)}
}

// forgeCLIFailure is what the command line of a forge said when it failed. The refusals that people meet before they set anything up are typed, so that a client can say them in the user's language; the message stays what the command line said.
func forgeCLIFailure(ctx context.Context, cwd, bin, command, said string) error {
	msg := bin + " " + command + ": " + said
	code := forgeRefusal(said)
	if code == "" {
		return errors.New(msg)
	}
	refused := &protocol.CheckoutError{Code: code, Message: msg, Forge: forgeOfCLI(bin)}
	if code == protocol.CheckoutErrForgeSignedOut {
		refused.Host = signedOutHost(ctx, cwd, refused.Forge, said)
	}
	return refused
}

var refusedAddress = regexp.MustCompile(`https?://([A-Za-z0-9.-]+(?::[0-9]+)?)/`)

// signedOutHost is the server that a command line of forge has no account for: the one whose refusal it printed, else that of origin in cwd, "" when neither tells.
func signedOutHost(ctx context.Context, cwd, forge, said string) string {
	if strings.Contains(said, "401") {
		if m := refusedAddress.FindStringSubmatch(said); m != nil {
			host := protocol.NormalizeForgeHost(m[1])
			// GitHub and its tenants have the API on a host of its own.
			if web, ok := strings.CutPrefix(host, "api."); ok && (protocol.ForgeForCloudHost(web) == forge || strings.HasSuffix(web, ".ghe.com")) {
				return web
			}
			return host
		}
	}
	if cwd == "" {
		return ""
	}
	origin, _ := remoteURL(ctx, cwd)
	remote, ok := forgeRemote(origin)
	if !ok {
		return ""
	}
	host := remote.Host
	if remote.SSH() && protocol.ForgeForCloudHost(host) == "" {
		host = defaultForgeResolver.sshHostname(ctx, host)
	}
	return protocol.ForgeWebHost(forge, host)
}

func forgeRefusal(said string) protocol.CheckoutErrorCode {
	s := strings.ToLower(said)
	has := func(texts ...string) bool {
		for _, t := range texts {
			if strings.Contains(s, t) {
				return true
			}
		}
		return false
	}
	switch {
	case has("not a git repository"):
		return protocol.CheckoutErrNotGitRepo
	case has("no git remotes found"):
		return protocol.CheckoutErrNoForge
	case has("none of the git remotes configured"):
		// gh also names its sign-in here, for a GitHub of one's own.
		return protocol.CheckoutErrForgeUnknownHost
	case has("auth login", "not logged into any", "http 401", "401 unauthorized", "bad credentials"):
		return protocol.CheckoutErrForgeSignedOut
	}
	return ""
}
