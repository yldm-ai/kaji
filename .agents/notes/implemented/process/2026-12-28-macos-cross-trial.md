# Agent Note: Trial macOS cross-builds

Status: implemented

## Problem

The repository's desktop release build runs on macOS and needs private modules and signing credentials. That path cannot safely answer whether Linux cross-compilation is viable without starting a release or exposing credentials.

## Decision

The repository carries a manually triggered `.github/workflows/macos-cross-trial.yml` workflow. It runs on Ubuntu, stages the Apple SDK with `ShintoKosei/macos-cross-action`, builds the public `apps/cli` module for arm64 and x86_64 with Go's build parallelism limited to 6, packages both slices into one ad hoc-signed trial app, and uploads the result for inspection. The workflow reads no secrets and performs no notarization or release operation.

The trial covers the public CLI because the desktop app depends on private modules that the release workflow supplies through credentials. A successful CLI package establishes that the action can stage the SDK, cross-link Kaji's Go dependency graph, and produce a macOS bundle without making a release claim.

## Alternatives considered

- Running the existing desktop release workflow would exercise more code, but it requires private-module access, signing certificates, notarization credentials, and a release-oriented workflow.
- Building only one architecture would be cheaper, but the trial would not verify the universal package path used for both supported Mac architectures.

## Consequences

The action and its exact commit are now visible in a reviewable, manual workflow. The workflow downloads an Apple SDK and consumes an Ubuntu runner when someone starts it. The produced app is ad hoc-signed and suitable for inspection, but it is not a notarized release.
