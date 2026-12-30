# Agent Note: A Windows host is reached in WSL

Status: implemented

## Problem

A rollout skipped a Windows computer whose daemon runs in WSL2: "the host's OS or CPU is not supported: MINGW64_NT…". The tunnel to the daemon works, because Windows forwards its loopback ports to WSL2, so the host is online. Commands over SSH, however, run in the shell that the sshd of Windows starts, here Git Bash. The probe looked at Windows, where Kaji [has no releases](../process/2026-12-27-no-releases-for-windows.md). The daemon stayed at its old version and missed what newer ones bring, such as [EveryAPI by itself](2026-12-30-a-host-that-joins-gets-everyapi-by-itself.md).

## Decision

- **Every script that Kaji streams over SSH begins with `packages/sshtunnel/enter_wsl.sh`**, which `runSSH` puts there. In Git Bash, MSYS2 and Cygwin it passes the rest of the stream to a shell in WSL. Probe, delivery, setup and the commands of a rollout thus all see the same Linux computer. On macOS and Linux it is one `uname`.
- **The arguments go through stdin**, quoted by bash. `wsl.exe` parses its command line in its own way, and MSYS2 rewrites arguments that look like paths.
- **The distribution is a running one with `~/.kaji`, or else the default one.** Those of Docker, Rancher and Podman never count. A stopped distribution is not started to look into it: no daemon runs there.
- **`Program Files\WSL\wsl.exe` goes before the one on the PATH**, which can be an alias of the Store that does not start in an SSH session.
- **Without a distribution the host stays unsupported**, and the reason names WSL.

## Alternatives considered

- **An option in the address of the host, such as `wsl=Ubuntu`**: it is explicit and allows any distribution. Every existing host would have to be changed by hand, and the hub, the app and the CLI would have to carry it.
- **Ask for the platform first and then build a `wsl.exe` command line**: the script would need no prelude. It costs every host one more connection for each command, and brings back the quoting of two shells and `wsl.exe`.
- **An sshd in WSL**: nothing changes in Kaji. Each user has to set it up and forward a port to it.

## Consequences

- The daemon has to belong to the default user of the distribution. A Kaji home elsewhere is found only in the default distribution.
- An sshd of Windows that starts `cmd.exe` or PowerShell works only if `sh` and `bash` are on its PATH. There `bash` may be that of Windows, which enters the default distribution by itself.

## Verification

- `TestAWindowsHostIsProbedInWSL` and `TestABuildIsDeliveredIntoWSL` in `packages/sshtunnel` run the real scripts against stand-ins for Git Bash and for a `wsl.exe` that answers in UTF-16.
- Not run: a real Windows computer. The one of the report could not be reached from where this was written.
