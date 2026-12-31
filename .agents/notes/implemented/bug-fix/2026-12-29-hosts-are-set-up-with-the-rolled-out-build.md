# Agent Note: A new host is set up with the build that a rollout made here

Status: implemented

## Problem

The pool created cloud nodes and destroyed them again, each time with "kaji 0.2.2.125 is not a published release". A daemon installs its own version on a node. When the node has another platform, which is always so for a control computer that is a Mac, it downloaded that version from GitHub. With the rollout target `release` or `github` the version is not there yet: nodes come first and the upload last, and an upload that a newer build overtakes is left out for good ([2026-12-26-releases-from-a-local-build](../feature/2026-12-26-releases-from-a-local-build.md)). The Linux build was on the same computer all the time, in the directory of the rollout.

## Decision

- **The rollout's build first**: `rollout.ForHost` is the `Release` source of `sshtunnel.BootstrapOptions` for cloud nodes and for `kaji host`. It looks for a finished build of exactly the wanted version in `rollouts` in the Kaji home, checks its SHA-256, and only else asks `backendrelease.ForHost` for the official release. The order in `PlanInstall` stays: the own binary, then `remote_install`, then this source.
- **The newest of several**: a build that was overtaken before any node got it leaves its number to the next one, so two builds on disk can have one version. The one built last is the one that was rolled out. The publication in `publish.json` comes after them and has the platforms that no node had.
- **The build that runs, even before its tests passed**: a build gets its `build.json` only at the end of its checks. On 2026-12-31 one was installed on the control computer while they still ran, and each new node was paid for and then failed with "not a published release". `ForHost` therefore also takes a build without `build.json` whose file for this platform has the same bytes as the running program. `build.json` still says alone what may be rolled out or released.
- **Linux is built while the pool is on**: a rollout builds only the platforms that the hosts have ([2026-12-26-a-rollout-builds-and-tests-at-the-same-time](../feature/2026-12-26-a-rollout-builds-and-tests-at-the-same-time.md)). When the pool has destroyed its last node, no host may be left that asks for Linux, and the next node would find no build. `rollout.WithCloud` adds both Linux platforms unless `rollout.platforms` or `--platforms` says what to build.
- **A rolled-out daemon knows its own binary**: its file is called `kaji-cli` and not `kaji`, so a control computer with Linux did not send its own binary either. `cloudBootstrap` accepts both names.

## Alternatives considered

- **Install the latest published release and let the rollout update the node**: it also works when the rollout runs on another computer. The node starts with an older daemon than the one that drives it, and is restarted by an update just when it gets its first work.
- **Publish before the nodes get the build**: every version that runs could be downloaded. It would undo the decision that a build reaches everybody only after it worked on a node, and all nodes would wait for the upload.
- **Wait and try the download again**: a version that was left out never comes, and the machine costs money meanwhile.

- **Write `build.json` before the checks**: no comparison of files would be needed. A rollout takes a commit with this file as checked and would release it.

## Consequences

- A build whose checks fail is removed. If it runs on this computer all the same, hosts of other platforms have no source again until another version is installed.
- A development build that was rolled out can be installed on hosts of other platforms too, which had no source before.
- The daemon looks only in the default directory. With `kaji rollout --dir`, or when the watch runs on another computer than the one that creates the nodes, a node of another platform still needs the published release.
- A rollout on a computer whose pool is on builds two more platforms when no host has them.

## Verification

`TestForHostTakesTheBuildOfARollout` covers the newest of several builds, damaged files, the publication and versions without a source. `TestForHostTakesTheBuildThatRuns` covers a build without `build.json`, another one of the same size and one that still compiles. `TestWithCloudBuildsForLinux` covers the platforms. No test creates a machine at a provider.
