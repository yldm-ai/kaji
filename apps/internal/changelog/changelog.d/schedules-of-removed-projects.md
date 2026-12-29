### Workspaces and projects

- Removing a project pauses the schedules that work in it. They keep their settings and can be resumed.

### Bots and automation

- A schedule due in the seconds before the computer wakes up runs then, and is not skipped until its next time.
- A schedule that is deleted while its pre-run command runs starts no chat any more.
- A bot keeps its chat after a scheduled run that is set to archive when finished.
- An interval such as `@every 6h` keeps its times when Kaji restarts or the computer sleeps.
- A webhook event that has to wait for a busy chat counts once for the run limit of its schedule.
- The check of an arena passes when its command succeeds and leaves a program running in the background.
- Auto-run leaves the cards of a removed project as they are.
