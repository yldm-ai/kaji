# Agent Note: Cloud nodes come with Tinydroid and adb

Status: implemented

## Problem

[Tinydroid](2026-12-29-tinydroid-android-device.md) is the only Android device that a cloud node can run, since most have no KVM. `kaji simulator ls` listed it there as unsupported until somebody had installed the program, its image and `adb` by hand, on every node again.

## Decision

- **`provision.sh` has a layer `android` with `adb` and `tinydroid`.** It is no image layer to choose. The image build installs it with [`base`](2026-12-26-cloud-nodes-start-from-layered-images.md), and the daemon runs it on nodes of Kaji's image layers. On arm64 it is empty, because neither has a build for it.
- **Both versions are pinned with a SHA-256 in the script**, unlike the other tools. Tinydroid must stay at 0.11.1 unless a license is bought: it is the last release under the Apache License 2.0. From 0.11.4 on Tinydroid is under the PolyForm Noncommercial License, and nodes do business work.
- **`adb` comes from Google's platform-tools**, downloaded by each node or image build from Google. The repository and the releases of Kaji carry neither program, and the daemon on macOS gets nothing.
- **The installation starts Tinydroid once as root.** The first start writes `image/system/etc/tinydroid.version`. Without that file every start tries to write it, and fails for the user of the daemon because the folder belongs to root. The start also proves that the program runs on the machine.
- **Nodes that exist already get it from the daemon that manages them.** `Manager.keepAndroid` runs over SSH while a node comes up and at the minute check of a ready one. The node's record keeps a hash of the script (`CloudNodeRecord.Android`), so a changed script runs once more on each node; where the tools are current it ends without network.
- **A failure never costs the node.** It is logged and tried again after an hour. The release of one small project may disappear, and agents do not need it.
- **A program that somebody else put into `/usr/local/bin` stays.** Kaji's own ones lie in `/usr/local/lib/<tool>-<version>`, with a link in `/usr/local/bin`.
- **The remote desktop stayed off initially.** That part was later superseded so cloud nodes default `remote_desktop` on once for Tinydroid while preserving manual switch-off; see [owner pairing and cloud-node remote desktop defaults](2026-12-30-owner-pairing-and-cloud-remote-desktop.md).

## Alternatives considered

- **Both tools in the list of `base`**: no further layer and no step in the daemon. A node without an image would then fail when the Tinydroid release cannot be downloaded, and nodes that exist already would get nothing.
- **The node's own daemon installs them**: Linux hosts that are no cloud nodes would get them too. It would need root there, and would change computers that people set up themselves.
- **The current version of Tinydroid**: more apps work with it. Its license forbids business use without payment.
- **The `adb` package of Ubuntu**: signed, and free of the terms of Google's SDK. The version is what the archive has at the moment, so it cannot be pinned with a checksum.
- **Writing the version file from the script**: no start as root. It would hold a constant that nothing checks and that changes with each version.

## Consequences

- A node downloads 47 MB and uses about 127 MB of disk. It took 8 seconds at Azure.
- An upgrade of the pinned Tinydroid waits until none runs on the node, because the start during the installation needs the one place that a computer has.
- Plain Ubuntu nodes (`--image ubuntu`) get neither, as they get no other tools.
- Apps that only newer versions of Tinydroid run do not work on nodes.

## Verification

- `android_test.go`: a new node, a node whose record lacks the revision, plain Ubuntu, and a failure with its retry.
- By hand on 2026-12-30 on an Azure node with Ubuntu 24.04 for amd64: `install android`, a second run without effect, a wrong checksum, a foreign `adb`, and `uname` reporting arm64. A daemon of release 0.2.3.172 with a home of its own then listed Tinydroid as off without a reason against it, started it in 2 seconds, `adb shell getprop` answered with Android 11 and API 30, and stopping left no process.
- Not run: an image build, and the installation through the daemon's SSH connection on a real node.
