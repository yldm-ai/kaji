# Agent Note: Trial macOS cross-builds

Status: implemented
Archived: 2026-12-30

## Problem

The repository's desktop release build runs on macOS and needs private modules and signing credentials. That path cannot safely answer whether Linux cross-compilation is viable without starting a release or exposing credentials.

## Decision

**The trial was never run, and the workflow was removed on 2026-12-30.** So nothing is known about whether Kaji can be built for macOS on Linux this way. Even a good result would have said little about the release: the CLI is cross-compiled without cgo already, and the desktop app needs the private modules that the trial left out. The rest of this note describes the workflow as it was, for somebody who wants to try again.

The repository carried a manually triggered `.github/workflows/macos-cross-trial.yml` workflow. It ran on Ubuntu, staged the Apple SDK with `ShintoKosei/macos-cross-action`, built the public `apps/cli` module for arm64 and x86_64 with Go's build parallelism limited to 6, packaged both slices into one ad hoc-signed trial app, and uploaded the result for inspection. The workflow read no secrets and performed no notarization or release operation.

The trial covered the public CLI because the desktop app depends on private modules that the release workflow supplies through credentials. A successful CLI package would have established that the action can stage the SDK, cross-link Kaji's Go dependency graph, and produce a macOS bundle without making a release claim.

## Alternatives considered

- Running the existing desktop release workflow would exercise more code, but it requires private-module access, signing certificates, notarization credentials, and a release-oriented workflow.
- Building only one architecture would be cheaper, but the trial would not verify the universal package path used for both supported Mac architectures.

## Consequences

The question is open, and no workflow downloads an Apple SDK or runs a third-party action for it. The workflow is in the history of the repository at `95070203cb`.
