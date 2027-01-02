# Agent Note: Two release channels, canary and release

Status: implemented

## Problem

A version of Kaji reached people in several ways with different gates. The release workflow made its result the latest release at once, without any test of the running daemon. `kaji rollout` gave a build to the hosts in use first and uploaded it afterwards, so a broken build was found on a computer that somebody worked on, and health was the only question asked: a daemon that starts but cannot start an agent passed.

## Decision

There are exactly two channels, `canary` and `release`. A version is a canary first, and only an acceptance on a new cloud host makes it the release. The code is `packages/daemon/release/rollout/canary.go` (checks), `publish.go` (the gate) and `apps/cli/internal/daemoncmd/rollout_canary.go` (the fleet).

- **A channel is a mark on GitHub, not another build**: a canary is the prerelease `vX.Y.Z.BUILD`. The promotion removes the prerelease mark and makes it the latest. What was tried is byte for byte what is released, and no updater, installer or website had to change, since all read the latest release.
- **Order**: build, upload as a canary, accept, promote, roll the fleet. Nothing passes the gate by: a rollout that goes on after a restart gets there before its nodes do, and a runner without a way to try canaries refuses them.
- **Seven checks, all required**: a new cloud host, the install from the canary channel, the hosts online (the new one and all that were before, except cloud nodes that are gone, since the pool destroys idle ones at any time), the agents (one at least, and all that worked before), the modes in which sessions start, a real session that repeats a random word, and the event of its end at the control computer. A check that did not run did not pass.
- **One other host may go offline meanwhile**: on 2027-01-02 the canary 0.3.0.118 was refused because a free cloud machine stopped during its acceptance, and a closed laptop had done the same before. Such a refusal stands until the next merge, although it says nothing about the version. The canary runs on its own node only, so what it breaks for others goes through the control computer and takes more than one along. A single host that is still away after the five minutes is therefore named in the detail of the check and does not fail it, if at least three others stayed. Two fail it, as does the node itself, and in a small fleet already one.
- **The modes are tried as the app and as a command line**: 0.2.5.122 ran every session of the app with full access although the user had chosen to be asked. The daemon treats the two kinds of clients apart and the acceptance was only a command line, so every check passed, and so did the unit test that was changed along with the code. What the check expects is therefore a promise to the user: a chosen `default` is kept, and a session without a mode starts in the default that the agent's own snapshot names. Comparing with the snapshot lets a deliberate change of that default pass, such as the one to full access for all agents. The names that agents have for the mode that asks count as the same. A chosen mode that is not kept fails at once: the daemon takes it as it was sent, so no slow start explains a wrong one, and a defect that comes now and then would pass at a second look. The rest is looked at again for two minutes for each agent: a broken connection, a list of modes that is still empty, and the mode of a session that names none, which the daemon reads from a snapshot that can be late.
- **Claude Code and Codex through EveryAPI answer across the update, which is recorded and not required**: the check `session` asks the first ready agent, which was OpenCode in every acceptance so far, so the two agents that people use most were never asked anything. Each now answers once before the install and, after the last check, again in the same session. That covers the agent, its way through EveryAPI, the stored session and its continuation under the new version. The answer before the update tells an outage of EveryAPI or a new Claude Code from a defect of the version: without it the agent is `not checked`. After the update a second try in a new session follows, since a gateway can fail once. The results are in `Acceptance.Recorded`, which nothing that decides reads.
- **A turn that hangs before the install is stopped**: a turn that no agent worker has taken yet, or that runs in the daemon because no worker could be started, keeps the daemon from being replaced, so the install would time out because of an agent of the release before. A turn in a worker does not hold up the install, but it would go on into the new version. A failed install is therefore not explained by a turn that hangs in a worker.
- **To be decided on 2027-01-15, or after 20 versions if that is later**: without a false `FAILED` in the log of the rollout (`recorded, not required`), the results move to the checks and the names of the agents to `AcceptanceChecks`. Until then they stop no bad version.
- **A check looks only at the canary on the new node**: the control computer and the computer that runs the rollout still have the release before. A check of their code would also refuse the version that repairs it. The checks themselves are those of that release too, so a change of what `default` means is refused until the computer that runs the rollout was updated by hand.
- **A failure is a verdict, an upload error is not**: a failed check ends the rollout with `rollout.failed` and the version stays a canary. An upload or a promotion that fails is tried again.
- **A cloud host that does not come up is no verdict either**: the canary was not installed yet, so it says nothing about the version. A machine that does not start is first [replaced in another zone and at the next provider](../bug-fix/2026-12-31-a-machine-that-does-not-start-is-replaced.md). When none comes up, another host is made after 20 minutes, 18 times at most, since each one costs money while it starts; then the rollout ends as with a failed check. A newer commit does not wait for that. On 2026-12-31 the gateway for the agents was out of reach for hours, and two good versions stayed canaries until the next merge.
- **The control computer makes the host with its own version**, and the canary is installed over it. That is also the update that every daemon goes through.
- **Money**: the host is approved with `WithinBudget` only. Without an enabled pool that covers it there is no host; the acceptance never agrees to a price.
- **The host is always destroyed**, also when the acceptance is cut off. It ends itself after 60 idle minutes, and the next acceptance removes what is left, by the name `canary-X-Y-Z-BUILD`. The rollout leaves such hosts out of the fleet.
- **The release workflow only makes canaries**. `kaji rollout promote VERSION` runs the same acceptance for them. It has no option that skips a check.

Development builds (`ssh`, `r2`, forks) are not versions of Kaji and are in no channel. Kaji Studio, Muse, Ops and the phone app have versions and feeds of their own, which the rollout fills after a release.

## Alternatives considered

- **A channel setting in each daemon**: people could follow canaries. It needs a second update feed and a way back from it, and nobody asked for canary users: the cloud host is the canary.
- **Build again for the release**: the version could lose a canary suffix. Then the released files are not those that were tried.
- **Create the cloud host with the canary at once**: it saves one install. The control computer would have to hand out a build that it does not run, which needs a change of the protocol, and the update from an older daemon would not be tried.
- **Try the canary on a host in use**: it costs nothing. It is the risk that this decision removes, and such a host hides what a new one lacks.
- **Roll the fleet while the acceptance runs**: hosts would have the build sooner, and a failure would find it on all of them.
- **Keep publishing in the background**: merges would not wait for an upload. The upload is now what the acceptance installs, so it comes first.
- **Ask an agent to run a command in each mode**: it would show that the agent obeys its mode, which the check of the modes does not. It costs tokens for every agent, and whether a model runs the command is not certain, so a good version could fail.
- **Require the two EveryAPI agents at once**: it would stop a version that breaks them from today on. How often they fail for reasons of their own on a new cloud host is not known, and each false failure holds back a good version.
- **Ask them only after the update**: it saves a turn for each. A failure could then come from EveryAPI as well as from the version, and the continuation of a session over an update would not be tried.
- **Retry every check**: a crash that comes now and then would pass at some point. Only what happens before the install is repeated.
- **Demote a release when a host of the fleet fails afterwards**: daemons may have installed it by then, and one host can fail for reasons of its own. The rollout stops and reports; `gh release edit vN --prerelease` demotes by hand.

## Consequences

- No host in use gets a version that did not start an agent elsewhere.
- Each version takes the upload and the acceptance longer, and merges wait meanwhile and share the next build. Each acceptance pays for a cloud host for that time.
- The recorded answers take four short turns of two agents for each version, and some minutes when an agent hangs.
- A control computer without a cloud account or an enabled pool releases nothing.
- The target `github` still makes unsigned releases when there is no key ([2026-12-26-github-rollouts-are-releases](../feature/2026-12-26-github-rollouts-are-releases.md)). The acceptance does not object: it shows that the version works, not that other daemons trust it. `kaji rollout promote` does refuse an unsigned canary.
- A host of the fleet that goes offline during the acceptance, even a laptop that is closed, fails it. `kaji rollout now` tries the version again.
- Canaries that failed stay on GitHub as prereleases, and their numbers are used up.
- Builds that an older watch left waiting for their upload in `publish.json` are not published any more.

## Verification

`canary_test.go` runs the acceptance against a fleet in memory, with a failure in each check, and the gate. `rollout_canary_test.go` starts sessions in each mode on a daemon behind another one, as the app and as a command line; it fails with the line that 0.2.5.122 had. It also asks an agent twice in one session, and ends a turn that hangs. The tests of the gate show: no node gets a build that was not accepted, a restart goes on with the canary, and an upload and a cloud host that did not come up are tried again. `TestRelease` covers what counts as a published canary. `TestIndependentReleaseChannels` holds the workflow to prereleases. None of them creates a cloud host or shows that GitHub answers the same; only a rollout from the control computer does.
