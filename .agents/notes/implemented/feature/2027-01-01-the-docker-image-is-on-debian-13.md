# Agent Note: The Docker image is on Debian 13

Status: implemented

## Problem

The image was based on Debian 12, whose regular security support ended on 2026-07-11; only LTS is left. The example image with agents took Node.js from Debian. Debian 12 has Node 18 and Debian 13 has Node 20, both past their end of life (2025-04-30 and 2026-04-30), so a newer base alone leaves the agents on a Node.js without fixes.

## Decision

- **`deploy/docker/Dockerfile` builds on `golang:1.27-trixie` and runs on `debian:trixie-slim`.** The Debian packages it installs keep their names.
- **`deploy/docker/Dockerfile.agents.example` copies Node 24 from `node:24-trixie-slim`**: the `node` program and the `npm` package, which also holds npx. The links in `/usr/local/bin` are made anew.
- **The Node image must be of the same Debian release as the base.** The program is linked against the C and C++ libraries of the system. On amd64 and arm64 it needs only `libc6`, `libstdc++6` and `libgcc-s1`, which `debian:trixie-slim` has.
- **OpenCode comes from the npm package `@opencode/cli`.** That is OpenCode 2. `opencode-ai`, which the example installed at first, stays at 1.x, and Kaji refuses that version.
- **The installation ends with `chown -R kaji:kaji /home/kaji`.** npm runs as root with that home folder, and the setup of OpenCode leaves its data folders there. OpenCode 2 then ended at its start, because `kaji` could not open its log. The entrypoint hands over only the top folders.
- **The tags are not pinned to a digest.** A rebuild after `docker pull` takes the patch releases of Debian and Node.

## Alternatives considered

- **Node.js from Debian 13**: one `apt-get` line, and Debian carries the package. It is Node 20, past its end of life upstream.
- **The NodeSource apt repository**: gives a Node 24 that `apt-get upgrade` keeps current. It adds a third-party repository and its signing key to every image that is derived from the example.
- **The archive from nodejs.org**: no second image to download. The Dockerfile would then choose the archive for the architecture, check its sum and carry an exact version that somebody has to raise.
- **Copy all of `/usr/local` from the Node image**: shorter. It also brings Yarn links that point to nothing, the entrypoint of that image, Corepack and the headers.

## Consequences

- OpenSSH goes from 9.2 to 10.0. It has no DSA keys, and a `~/.ssh/config` that names `ssh-dss` stops every connection with "Bad key types" until the option is removed. Devices that know only DSA need the package `openssh-client-ssh1`.
- `ssh-keygen` makes Ed25519 keys by default instead of RSA, and `last` and `lastlog` are gone.
- Images derived from this one get the packages of Debian 13, such as Python 3.13 instead of 3.11. Native Node modules that were built for Node 18 have to be built again.
- The example has no `nodejs` command, only `node`, and Debian does not know that Node is there: `apt-get install npm` would add a second one.
- The main image grows by 8 MiB unpacked, and the example shrinks from 2569 to 1902 MiB: npm 11 leaves out the musl builds of Claude Code and OpenCode, 536 MiB that npm 9 of Debian 12 installed beside the ones for glibc.
- Node 24 gets fixes until 2028-04-30 and Debian 13 regular ones until 2028-08-09. Dependabot would not report the end of the base: it does not compare tags without a version, such as `trixie-slim`, or with another suffix.

## Verification

By hand on 2027-01-01 on arm64:

- Both images build. The main one turns healthy, serves the web app and runs the daemon as `kaji` below `tini`.
- Volumes written by the image on Debian 12 (a setting, a project, a knowledge entry and two sessions of the demo provider) read the same in the new one, with the same owners and no new warnings. This holds for named volumes and for bind mounts.
- `node`, `npm`, `claude`, `codex` and `opencode` print their versions as `kaji`.

On amd64 only the installation of the Debian packages and the libraries of `node` were checked, under emulation. Agents were not signed in.

The check of the versions missed that Kaji refused OpenCode 1. By hand on 2027-01-01 on amd64, with the program of release 0.2.6.100 in place of the compiled one:

- In the example image `kaji provider ls` lists OpenCode 2.7.0 as ready, and a session with one of its free models answers. Nothing below `/home/kaji` belongs to root.
- A volume with a project, a demo session and an SSH key from the image on Debian 12 reads the same in the example image on Debian 13.
