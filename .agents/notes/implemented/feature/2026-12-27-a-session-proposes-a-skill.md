# Agent Note: A session proposes a skill

Status: implemented

## Problem

A session sometimes works out how a task in several steps is done well: how a release is prepared, how a kind of fault is found. A rule for the project is one sentence and cannot carry it. A skill can, but only the user could write one, by hand and outside of Kaji.

## Decision

- **A session offers a skill with `propose_skill`**: a name, a description by which agents choose it, the instructions and one sentence on why it will be needed again. The proposal is part of the session's snapshot, so it survives a restart and reaches every client.
- **Nothing is installed until the user agrees.** A skill reaches every later session of the computer, and what a session read on a web page must not get there by itself. The card opens the whole text, which can be changed; exactly what the user sees there is installed. Characters that nobody would see are written out before.
- **Installing needs the permission to manage the host**, declining only that to change the session. `kaji skill accept` refuses to run for a session.
- **The skill is one more installed skill.** It goes to the folders that repository skills use, through the same transaction, is listed with them as coming from a session, and is removed there. It has no source, so nothing looks for a newer version of it.
- **A name that is taken is refused**, when it is proposed and again when it is installed. The proposal then stays, so the user can choose another name.
- **It stays rare**: one skill at a time for a session, one of a name at a time on the host. A session whose skill was declined cannot offer another, and what the user decided about is not offered again in that project.
- **Known secrets of the workspace are masked** before the proposal is kept.

## Alternatives considered

- **Writing a skill after every long session with a model**: it costs a request for each session and yields skills nobody asked for, each of which every later session reads the description of.
- **Installing at once, with a list to clean up later**: a planted instruction would reach later sessions unseen.
- **Skills with scripts beside the text**: a user can review a page of text on a card, not a folder of programs. Those come from a repository, where every file is shown first.
- **Offering changes to installed skills**: a skill of a repository would differ from its commit, and one the user wrote is the user's. Left out.

## Consequences

- The tool's description is part of what each session with the Kaji tools reads.
- A session snapshot has one more field, and the hand-written codecs fall back to the general one while a proposal waits.
- An older app does not show the card; `kaji skill proposed` does, and the proposal waits.

## Verification required

`TestProposeSkillTool` covers what is accepted and refused and that a no counts, `TestSkillProposalIsInstalledWhenTheUserAgrees` the request that installs or declines, the tests in `skills/proposed_test.go` the names and the installed file, `TestCLIProposedSkills` the commands, and `TestKajiSkillProposal` the way from the card over a taken name to the list in Settings.
