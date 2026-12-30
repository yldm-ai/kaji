# Agent Note: Mac builds of one computer keep one identity

Status: implemented

## Problem

macOS asks before a program may reach the local network, and remembers the answer for the program's code signature. A daemon that launchd runs as an agent is not exempt. Builds of `kaji rollout`, `kaji daemon swap` and the desktop app's local update had no identity in their signature: `codesign` signed them ad hoc on a Mac, and builds from Linux had only what Go's linker writes for arm64. Such a signature stands for the hash of the build, so each replaced daemon was a program that macOS had never seen. The question came again after every rollout, and dozens of entries named `kaji-cli` piled up.

## Decision

The computer that builds signs `kaji-cli` for Macs with a key and a self-made certificate of its own, in `packages/daemon/release/devrelease/macsign.go`.

- **The identity** is the designated requirement `identifier "dev.yldm.kaji.kaji-cli.local" and certificate leaf = H"…"`, as `codesign` writes it for such a certificate. Every build with the same key fulfills it, and nobody without the key can.
- **The key** is `mac-signing.pem` in the Kaji home, with mode 0600, made at the first build. A file that cannot be read stops the build instead of being replaced, because a new key makes every Mac ask again.
- **In Go, on every system**: most rollouts are built on Linux, where there is no `codesign`. On a Mac the same code runs, so no keychain asks for a password during an unattended build.
- **Before the hash is taken**, as [the kaji command is a link to the daemon's build](2026-12-26-the-kaji-command-is-a-link-to-the-daemons-build.md) requires: hosts recognize a build by its hash and never sign it again.
- **Official releases** keep their Developer ID and `dev.yldm.kaji.kaji-cli`. Local builds have an identifier of their own, so that two programs with different certificates do not claim one name.

`github.com/blacktop/go-macho` lays out the file and hashes its pages. For a certificate that is not Apple's, its requirement holds only the identifier, so `macSigner.finish` puts the full one in and signs again with `github.com/smallstep/pkcs7`.

## Alternatives considered

- **An ad hoc signature with a requirement that names only an identifier**: it needs no key. Any program could take the identifier and with it the permission, for which [the app does what kaji ui may not](2026-12-26-the-app-does-what-kaji-ui-may-not.md) rejected it already.
- **The Developer ID for local builds**: Apple recommends an identity that it issued. The certificate would have to be on every computer that builds, and whoever takes it from there can sign as Kaji for everybody.
- **`codesign` with the certificate in a keychain**: no code of our own. It works only on a Mac, and the keychain asks before it lets a program use a key.
- **Sign on each Mac that receives a build**: the hash would change, by which rollouts recognize it.
- **`github.com/anchore/quill`**: it signs from Linux too, but brings the AWS SDK and a terminal interface, and its requirement for such a certificate has only the identifier as well.
- **`AssociatedBundleIdentifiers` in the launchd definition**: macOS would ask for Kaji.app instead. Many hosts have no app, and an app of another signer does not count.

## Consequences

- Each Mac asks once more, for the first build that is signed this way. The entries of older builds stay in System Settings until they are removed there.
- Builds of another computer have another key, and macOS asks once for each. Whoever moves rollouts to another computer copies `mac-signing.pem` along.
- Whoever reads the key can make a program with the permissions of `kaji-cli`. They can read the daemon's credentials from the same folder already.
- The signature is not notarized, as before. The time of signing is in it, so two builds of one commit differ in their hash.
- The desktop app itself, `make build` and `make cli` are signed as before.

## Verification

`macsign_test.go` signs two builds for each processor and compares their requirements, and checks the certificate's signature. The macOS job of `ci.yml` runs it too, where Apple's `codesign` checks each build against the shared requirement and the build for that processor runs. On Linux, `rcodesign` 0.29 and `openssl cms` accepted the whole CLI for both processors. That macOS shows the question only once was not tried on a Mac.
