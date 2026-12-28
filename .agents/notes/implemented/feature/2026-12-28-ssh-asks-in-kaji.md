# Agent Note: SSH asks in Kaji

Status: implemented

## Problem

Kaji runs the system ssh client with nobody to ask. It took the key of every new host without a word, and a host that only knew a password was out of reach: Kaji showed the `ssh-copy-id` command for a terminal and left the rest to the user.

## Decision

- When the user adds a host in the app, or runs `kaji host install` or `kaji host add --bootstrap` at a terminal, a key that this computer does not know is shown with its type and SHA-256 fingerprint. Kaji connects only after the user trusts it, and ssh writes it into `known_hosts`. The answer is the fingerprint that was shown, which ssh compares once more. A jump host is asked about in the same way, one key after the other.
- A key that changed is refused as before. It is never a question.
- `StrictHostKeyChecking no` or `accept-new` in the user's own ssh config is a decision that was made already, so Kaji does not ask then.
- A host that takes no key of this computer can be signed in to once with its SSH password. This installs the public key that ssh offers the host, as `ssh-copy-id` does, and every later connection uses the key. When this computer has no key, `ssh-keygen` makes one without a passphrase, and the text above the field says so.
- ssh asks through `SSH_ASKPASS`, which is the running Kaji itself: `sshtunnel.AnswerSSH` comes first in `main` and gets the answer over a socket in a folder that only this user can open. The password appears in no argument, environment, file or log, goes out once, and only to the ssh process that Kaji started, so a jump host that asks for a password does not get it. An ssh that asks anything else is ended, since it would otherwise try empty passwords.

## Alternatives considered

- Keep the password and give it to ssh for each connection: every reconnection, and the daemon that links computers, would need it, so it had to be stored.
- An SSH client in Go: it would not know the user's ssh config, agent and jump hosts.
- `expect`-like answers through a terminal: the prompts differ between versions and servers, and Windows has none of it.
- Ask for the links that a daemon opens by itself as well: nobody is there, and the addresses that computers of a fleet tell each other would stop working. They still trust a new key on first use and refuse a changed one.

## Consequences

- `golang.org/x/crypto` is a new dependency of `packages/sshtunnel`, for its tests only. The other modules had it already.
- The app reads the ssh config with `ssh -G` once for each proxy it opens.
- Answers need OpenSSH 8.4 or later on this computer, which has `SSH_ASKPASS_REQUIRE`.

## Verification

- `packages/sshtunnel/askpass_test.go` runs the installed ssh client against an SSH server in the test: a new key, a changed one, another fingerprint, a wrong and the right password for both ways of asking for it, a jump host, and a config that accepts new hosts.
- The state of the add dialog, the dialog and the command are tested with a stand-in for ssh that asks as OpenSSH does.
- Not tried on Windows, and with no real remote host.
