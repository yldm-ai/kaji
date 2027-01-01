# Agent Note: A watch goes on in the newer build

Status: implemented

## Problem

`kaji rollout watch` decides whether all further releases go out, and runs as a service for days. The daemon beside it becomes each version that the watch rolls out, but the watch stayed the program it was started as. On 2027-01-01 the one that makes the releases was a day old and lacked every repair of the rollout since then, and nothing showed it. A restart by hand can cut off a release that is under way, and lost the build that was prepared for the next one.

## Decision

- **The watch replaces its own process by the daemon's build** (`rollout.Renewal`, `daemoncmd.newRenewal`), as `kaji control follow` does. `NewerDaemonBuild` names the build: the running daemon has run it, so it is there, trusted and newer. A service sees the same process.
- **A process must know the file that it runs from its start** (`daemoncmd.program`), and not ask for it later. On macOS `os.Executable` returns the path that was called. When that is `~/.local/bin/kaji`, each daemon that takes over [points it at its own build](../bug-fix/2026-12-26-the-kaji-command-is-a-link-to-the-daemons-build.md), so a later look would find that the watch runs the newer build already and would never renew it, without a word. `kaji control follow` had this fault.
- **It must happen only between two steps of the watch**, after six hours (`rollout.RenewAfter`). Nothing is built, published, tried or rolled out there, and all that the next step needs is on the disk, as it is for a restart.
- **The newer build rehearses first.** It runs the same command line with the hidden flag `--rehearse`, in the environment that it will get. That does everything up to the locks and reads the three state files, so a flag, a setting, a key or a state that it does not take is found while the old watch runs.
- **The clients for computers must rest.** `DesktopRunner.Hold` lets a release that is under way finish, and the tests that run ahead of one, and keeps the next from beginning. The process is replaced, so tests left running would belong to nobody. The watch goes on with its steps meanwhile and looks again after each.
- **Nothing is torn down before the replacement.** The process is replaced from within the loop, while it holds both locks, which the system releases with the program. When the replacement returns an error, the watch, its locks and its key are as they were. Each failure lifts the hold, and the build is not tried again by this process, only the next one. `selfupdate.Exec` ends the process when the replacement hangs, with a failure, after which the service starts it again.
- **The signing key goes only into the environment of the rehearsal and of the replaced process** (`Release.Environ`). `newRelease` took it out of the process's own, which builds and tests inherit. It must never be an argument or be printed.
- **The commit that was prepared is part of `state.json`**, see [a prepared build goes out first](../bug-fix/2026-12-29-a-prepared-build-goes-out-first.md). `state.json` also says which version watches, since when, and which build it refused and why, for `kaji rollout status`.

## Alternatives considered

- **End the watch with an exit code such as 75 and let the service start it again**: that is the least code, and `kaji` runs as the daemon's build after every start anyway. But it depends on how the service is set up, a watch in a terminal would just be gone, and the newer build would be tried out for the first time when the old one is no longer there.
- **Return from the watch, release the locks and then replace the process**: that is the tidy order, and how `control follow` does it. When the replacement fails after that, the watch has to be set up again, for which it needs the key that is no longer in its environment, and another rollout can take the lock in between.
- **Write the rolled-out build over the program of the watch** (branch `feat/rollout-renews-itself`): that also works for a program of its own, outlives a restart of the computer, and had a trial of one minute after which the previous file came back. But it leaves alone a program that lies among the daemon's versions, which is where `~/.local/bin/kaji` leads now, so the watch it was made for would not renew itself. It also needs a second record of trials beside that of the daemon.
- **Renew after each rollout**: repairs would take effect at once. It would also make every release depend on one more risky moment, and hold the clients back each time.

## Consequences

- A repair of the rollout reaches the watch up to six hours late, or later while the clients are built. An urgent one needs a restart by hand, and so does the first version that can do this.
- A build that passes the rehearsal and then crashes at every start is started again and again by the service. That was so after every restart before. `docs/development.md` has the way out.
- While the watch waits for the clients, or is at a long step after that, no other clients are built.
- A rehearsal that fails for a passing reason, such as a sign-in of `gh` that does not answer, also refuses the build. The next release brings the next one.
- Only a watch that runs in a release looks for a newer build, because `newerSelection` lets a development build choose none: somebody started it on purpose. Where the local daemon gets development builds (targets `ssh`, `r2`, and `github` without releases), a watch goes on in the first one and stays there until it is started again by hand.
- `kaji rollout desktop watch` and `kaji rollout phone watch` do not renew themselves.

## Verification

- `renew_test.go` runs watches in fake time: no look within six hours or during a step, no replacement while clients are built, no clients begun meanwhile, tests ahead of a release that count as work and do not start while held, and a watch and clients that go on after a rehearsal or a replacement failed or the build was withdrawn. `TestARenewalKeepsThePreparedBuild` continues from the state on the disk at the moment of the replacement.
- `TestANewerWatchGetsTheKeyAndTheCommandLine` runs a stand-in for the newer build, and replaces a real process by it: the process ID stays, and arguments, key and `KAJI_NO_FORWARD` arrive, while the environment of the watch lacks the key.
- `TestNewerDaemonBuildBehindTheKajiCommand` starts a process through a link and points the link at the newer build, which the process has to find. Without `program` it finds none on macOS.
- `TestARolloutWatchRehearses` rehearses while another watch holds the lock, also with a target and with states that do not work.
- It was not tried with a real release, or under launchd or systemd.
