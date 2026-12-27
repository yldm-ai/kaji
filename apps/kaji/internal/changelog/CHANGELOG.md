# Changelog

## 0.2.0 - 2026-12-25

- What you open and manage is now called a session instead of an agent, in the app and on the command line, where `kaji session` replaces `kaji agent`.
- This version cannot open the data of earlier versions: start with a new Kaji folder and pair your devices again.
- Update the desktop app, the command line, remote computers and the phone together, since they cannot connect to earlier versions.
- The 3D world is now an app of its own, Kaji Studio, with the same console inside.
- On iPhone and iPad, Kaji is an app of its own for following sessions, approving, starting work and notifications: terminals, scripts, browser profiles and editing files are now only on the computer, where a narrow window keeps the desktop layout, as the page in any browser does, on a phone too.
- You can call the agent of a session: the phone button above the conversation opens a voice call in which your words reach the agent as you say them and its replies are spoken, with keys for the speaker, the microphone and hanging up; the speech goes through the EveryAPI account of the computer that runs the session.
- Claude Code and Codex can use several accounts side by side: add one under the agent in Settings > Providers, and it signs in and keeps its settings and conversations on its own.
- A bot can answer in Telegram and Discord: give it the token of a bot made there, in the bot’s settings or with `kaji bots connector add`, and only the people you allow get an answer.

### Agents and models

- Claude Code now receives your answers to its question forms; it used to be told that you had not answered.
- Codex sessions from more than about two weeks ago can be imported again: Codex packs their files, and Kaji now reads those too.
- Rules you adopt are now kept by the computer and reach every session it starts, also those of boards, schedules, workflows and the `kaji` command, and Settings > Profiles & Skills lets you write, change and delete them; `kaji rule` does the same on the command line.
- Adding a skill also takes the address of its page on skills.sh, or the install command copied from there, and shows that skill only.
- A daemon that runs as a service finds agents installed in `~/.local/bin`, `~/.opencode/bin`, Homebrew and similar folders instead of showing them as not installed.
- Settings > Models & permissions > Backup models lists models that go on with a turn when its own model stops, such as with a used-up quota or a refused login, and the conversation says which one took over and why.
- MCP servers can be set once for all sessions, or for those of one project, whatever their agent: Settings > MCP servers, a project's settings and `kaji mcp` add, test and switch them.
- "Always allow" for a shell command can cover just what it does, such as `go test`, instead of everything the tool runs; it now survives a restart, and the session's settings menu and `kaji permit rules` list what is allowed and take it back.
- The models you or your organization list for Claude Code's own model menu (`modelPicker`) are offered in Kaji too, after the built-in ones or instead of them.
- Kaji's own agent gives a model of Ollama a context that holds a whole turn, instead of the 4,096 tokens in which it soon forgot what it was asked.
- A session that found out something lasting about a project can offer it as a rule for later sessions; it applies only after you review and adopt it.
- Skills can be installed from a repository, in Settings > Profiles & Skills or with `kaji skill add`: you see every file first, and exactly the commit you saw is installed.
- MCP servers that ask for a sign-in can be signed in to, in Settings > MCP servers or with `kaji mcp login`; the host keeps and renews the sign-in, and sessions never see it.
- Finished steps of OpenCode, Gemini and other ACP agents keep their command, file and output, and a Pi turn whose model request failed says so instead of ending as if it had worked.
- A turn that an ACP agent ended early, because it refused the request or reached a limit, says so instead of looking finished, and Muse Code starts with the command and environment you set for it.
- Codex sessions with sub-agents no longer end their turn early or mix the sub-agents' text into the reply, and imported Codex sessions show their messages and commands and can be continued.
- Stopping a turn or closing a session also ends the commands its agent started, instead of leaving them running on the computer.
- On Windows, an agent you just installed is found without restarting Kaji.
- A long turn that fills the context or loses its model goes on by itself like a short one, and a large picture of an earlier message can be marked up again.
- On a Mac you reach over SSH, agents find the login they keep in the keychain, as long as somebody is logged in at that Mac.
- The Auto permission mode has shell commands reviewed that could write outside the workspace through an option or after a `cd` that may not have run.
- Settings > Providers says which agents have a newer version, also those installed with npm, Homebrew, uv or pipx, and updates them all with one press; `kaji provider update --all` does the same.
- Token counts now cover every request of a turn and list cached input on its own, so the token budgets of goals and child sessions count what the agent really used; budgets of Codex sessions run out sooner than before.
- Agents are also found after a start from the Dock when your shell's profile leaves a program running in the background.
- "Allow once" and "Always allow" no longer make agents such as Gemini CLI, Qwen Code and goose save a permission for the whole project or for good.
- A session whose model service is overloaded or whose connection drops waits a moment and goes on by itself instead of stopping with an error.
- A session whose agent has deleted or lost its copy of the conversation goes on in a new one that starts with the chat history, instead of failing or forgetting everything.
- A Claude Code turn whose login, model or credit is refused now ends as failed, with the reason, instead of looking finished.
- The list of subagents names the model that really answers for each of Claude's subagents, next to its type.
- A turn that makes the same call 20 times in a row with the same result is stopped instead of running on; `turn_repeat_calls` in the daemon's settings changes the number, and 0 turns it off.
- Models you mark with the star in the model browser stand above all others there, in the model menu of the message box and on Home, and choosing one switches to its agent too.
- Settings > MCP servers and a project's settings find servers in the official MCP registry: a result shows who published it and the whole command or address, and fills in the form, where keys go to the secrets; `kaji mcp search` lists them.
- A session profile you add, change or delete works in new sessions at once, not only after the daemon starts again.
- Updating a plugin works for annotated Git tags, leaves a switched-off plugin off without starting it, and no longer waits for programs its build left running.
- A plugin whose server ended is shown as failed even while a program it started still runs.
- The version of an agent is no longer replaced by a warning that its program prints, and its updates are found again.
- The test of an MCP server also shows its tools with what each one does, folded under the server, and so does `kaji mcp test`.
- Sessions that may control a Mac can press buttons, choose menu items and fill in fields by name instead of guessing from a picture, without moving your pointer; password apps, System Settings and Kaji itself stay off limits.
- A goal that the agent reports as reached now ends also when its reason has a brace or a code fence in it, instead of starting another turn.
- Usage also shows Claude's weekly limits for Opus and Sonnet, finds the limits of Codex and Claude Code when Kaji cannot read their sign-in, and stays up to date for Antigravity while you use it.
- Importing a session of Codex or Claude Code lists only those you began there yourself, up to 100 each, by what you asked first, and opens one in the workspace of its folder instead of the one on screen.
- A session tells you when a shared MCP server gives its agent no tools, because it lacks a secret, its sign-in ended or it did not start, and Settings shows it too; several servers can be added there by pasting their `mcpServers` JSON.
- An agent that cannot reopen a conversation gets the chat history with each message instead of forgetting all that was said, and the chat tells you so.

### Swarms and parallel work

- Every worker of a swarm now gets its own worktree and its own pointer on the shared canvas by itself, so you see who is at work also when a swarm writes code, and painters no longer share a checkout.
- Every task you give out on any of your computers has a lasting record that `kaji tasks list` and `kaji tasks show` read and the control page lists: who gave it out, where it runs, its pull request, whether it was checked and why it failed, also after its session was archived or a computer went away.
- A Parallel Arena can run a check such as `make test` on each agent's result, and Kaji remembers whose work you kept: `kaji arena standings` and the launcher show it for each agent and model.
- When Kaji quits unexpectedly while a swarm works, a lead that was cut off too always waits for you; it sometimes went on by itself.
- A swarm now has a budget, $10 and 120 minutes unless you change it in Settings > Models & permissions > Limits: when it is used up its workers stop and the conversation says why, and `kaji swarm status` shows what was used.
- Workers of a swarm no longer wait for your permission to paint on the shared canvas or to report their progress, and a restart of Kaji no longer gives a swarm up to a minute more than its budget.
- The pointer of a painter that was stopped leaves the shared canvas at once instead of finishing its strokes.
- Computers can carry labels and taints that decide which automatic work they get, swarm tasks can ask for CPU, memory and priority, failed swarm workers try again by themselves, `kaji swarm status` and `kaji swarm events` show what happens, and workspace cleanup can remove the worktrees of finished workers.
- A swarm now has at most 32 tasks and 8 workers at once unless you raise it in Settings > Models & permissions > Limits, and painters' pointers leave the shared canvas when they stop work.
- A session that started others is told when Kaji quitting unexpectedly cut one of them off, no longer takes a turn for a permission request you already answered, and once it is archived the others ask you themselves.
- Sessions that end while the one that started them is busy are reported to it in one message, which costs one turn instead of one for each.
- A session that gives another round of work to a session it started is told when that round is done, too.

### Chat

- A side chat starts with four times as much of the conversation beside it, so it can answer about more than the last turn, and text selected in a reply can be asked about in one, on the phone too. On the desktop its messages take files.
- The model menu on Home has "Default", which leaves the model to the agent, and no longer lists the models you hid in Settings.
- "@" in the message box finds files and folders anywhere in the workspace, where it knew only those in its top folder.
- Rewind shows the message it goes back to and steps to earlier ones, a conversation can be copied or saved before it has loaded, and the notice of a retry counts down.
- For an agent that takes no messages during a turn, such as Claude Code, the menu beside Send and the phone now say that your message runs right after the turn, where they promised to steer or interrupt it.
- A form with the questions of an agent starts with nothing chosen, on the computer and the phone, so what you type goes out alone and no option goes along that you did not pick.
- A question of an agent can be declined, with a reason if you like, or put aside until later, and the conversation keeps what was asked and what you answered.
- A tool of an MCP server is named in words with its server beside it, such as "Take screenshot · browser", in chats, approvals and notifications.
- What a sub-agent did opens from its transcript, also a sub-agent that it started itself, on the desktop and the phone, and an open transcript no longer misses what happened while the connection was away.
- A permission request that arrives while you are about to answer a question waits behind it and no longer takes its place over the message box.
- A session shows its ID under its title on the phone, where a tap copies it, and the session menus on the phone and the desktop show and copy it too.
- Several messages sent into a running turn of an agent that takes none, such as Claude Code, now run in the order you sent them.
- An OPENAI_API_KEY alone no longer makes OpenAI read replies aloud or speak in voice mode, so set the text to speech address in the voice settings if you want that; on a device without speech recognition of its own, dictation now uses whisper.cpp or the voice service set up on the host, or tells you where to choose one.
- A press on a Mermaid diagram opens it large everywhere, and one that cannot be drawn shows its source from the left, as code does.
- Pictures that a tool returns to an agent, such as screenshots of a page, show beside the step in the chat and open large.
- `@` in the message box also lists the subagents that Claude Code finds in the project, in your own configuration and in plugins, and inserts what makes one of them run; `kaji provider agents claude` prints them.
- A reply is read aloud on the device in your hand, from its first sentence on and without its code, in the voice service you set up or else in the device's own voice, and the same button stops it.
- Code in replies, plans and documents is colored and has a copy button, tables can be copied into a spreadsheet, wide tables and diagrams open large, and a Markdown file shows its formulas, diagrams and front matter.
- A picture in a chat, a reply, a document or a file opens large on every device: zoom and move it, go to the other pictures around it, copy it, save it and, on a phone, share it.
- A side chat now only reads: it changes no files and runs no commands that could until you turn on "Allow changes" for it, also with `kaji session side-chat --allow-changes`.
- The menu of a chat saves the whole conversation as a Markdown file where you choose, on the phone too, next to copying it.
- With the new switch in Settings > Models, up to three replies you may want to send stand over the message box after a turn; Tab takes the first one, and nothing is sent until you send it.
- A conversation that goes on for days shows where each day begins, and every turn when its answer came.
- An opened step shows an edit as a colored diff, also for Codex and agents that speak ACP, whose edits showed nothing before, and a tool without output shows what it was asked.
- Going back to a message first shows which files change and which stay, and offers the files only when there is a checkpoint to go back to; `kaji session rewind --dry-run` lists them too.
- The lists for `@`, `/`, `$` and `#` in the message box put the best match first, so the file, command, skill or issue you name is on top even in a large project.
- The last line of a conversation stays in view when the message box grows, as with pictures or a long draft.
- Messages that wait when the daemon restarts reach the session once and in order, a finished turn no longer shows as failed because its worker process ended, and an error of a worker process says why it ended.
- The recap of a session you come back to begins with what you asked for in the first place.
- When you open a session that was quiet for five minutes, one or two sentences say where it stands; Settings > Models switches this off, and `kaji session inspect` shows it too.
- Settings > General > Translate replies shows the reply that ends a turn in the language of the app without a press, when it is written in another one.
- Press a picture waiting in the message box to draw boxes, arrows and numbered notes on it before you send it.
- A HEIC or AVIF photo you attach reaches every agent as a picture when the session runs on a Mac, or on Linux with the tools of libheif.
- Pictures you attach show as thumbnails in the composer as well, and open in full.
- Turning off "Press Enter to send" in Settings takes effect: Return starts a new line in every composer of the desktop app, and Command+Return or Ctrl+Return sends.
- Command+Return and Ctrl+Return deny an open permission request with the text as the reason, like Return, instead of sending the text as a message.
- Editing a queued message puts it ahead of what you have already typed.
- Settings > Models & permissions > Titles follow the conversation gives a session that moved on to other work a new title; one you gave yourself stays.
- A message to a bot or a group, a reply to a work item and a reply written on Home come back into their field when they cannot be sent.
- A reply in another language can be translated into the language of the app: Translate stands with its other actions, code and file paths stay as they are, and the original is one press away.
- A turn you stop says after how long it was stopped, and one cut off because Kaji quit unexpectedly says so instead of seeming to run on.
- While an agent works, the composer says that Return queues your message and which key steers the turn instead, and the thinking level shows beside the model.
- Opening a workspace from the sidebar shows the model its agent runs in the composer, not the one used last.
- A conversation with very long turns opens instead of losing the connection again and again, and a jump to an earlier message reaches it however far back it is.
- A message sent into a running turn that was not read there no longer stays in the chat twice when the app was away meanwhile.
- A command's long output keeps its end, where the failures are, and the output of a running command shows its last line.
- Files you attach to a question of another computer are sent with the answer.
- A permission you answered on another computer no longer shows up again right after.
- A step that worked says nothing more, a failed one stands out with its reason, and folded steps say how many failed.
- Rewinding a conversation removes exactly the turns after the chosen message, also those Kaji started by itself, and forgets a usage limit that a removed turn ran into.
- "Improve prompt" in the menu next to Send words your draft more clearly before you send it: commands, code and file names stay as they are, and Undo brings your own words back.
- A session you come back to marks where the messages begin that arrived while you were away.
- Stopping a turn that is only just starting stops it for good, queued messages keep their order around compactions and restarts, and a turn paused by a usage limit goes on soon after the computer wakes up.
- A picture you attach reaches Kaji Agent, Gemini CLI, Pi and other agents as a picture instead of a file name, and a photo taken upright reaches every agent upright.
- Point at a message you sent to see when you sent it, copy it, send it again, or change it and send the new version in its place.
- Shortcuts take you to your previous or next message in a conversation and reopen the browser tab you closed last.
- A file that could not be uploaded stays with your message, where you can try again or remove it, and the message no longer leaves without it.
- "Send later" in the Send menu keeps a message and sends it to the session at the time you choose, even with the app closed; `kaji session later` does the same on the command line.
- A button beside Send opens the message box to most of the window for a long message, where Return starts a new line; Escape makes it small again.
- On a Mac, a key that works in any app can put a picture of the window in front into your message; record it under Settings › Shortcuts, at "Attach a picture of the front window". Nothing is sent until you send it.
- While a session works, its current step is named once, in the title of its steps, and that title no longer spins while the session waits for your answer.
- The notification of a finished session takes your next message, and that of a question its options or an answer in your own words, without opening Kaji.
- Start typing without clicking a field first: the text goes into the message box, or into the new task on Home.
- The message field and its buttons in a chat, on Home and in the quick task panel now follow the app's language as soon as it is changed.
- The large message box keeps Send and its other buttons in view when the window is small.
- The last step of a running session shows its output as it comes and its end at once, on the computer and on the phone, where it could stay "Running" until the next step began.
- The fields and the button of the dialog that repeats a prompt stay inside its edge.
- A photo or a file shows in the composer while it uploads, the message waits for it, and one that cannot be uploaded says so.
- A new session or a fork that takes a while to start no longer replaces the conversation you have opened meanwhile.
- Two windows no longer bring back or remove each other's unsent messages, and sessions you read in one stay read in the other.
- A message sent into a running turn reaches the session once when the connection drops before the answer comes back.
- A stop that does not reach the computer says so, and the phone's stop button is off while the computer is away.
- A reason you wrote for a denial comes back into the message box when the denial does not reach the computer.
- What you type into a question form now also reaches Codex, Muse and OMP.
- The quick replies of the message box are your own list, in Settings > Prompts, and the same on the computer and the phone, where the pencil after the last one opens the list.
- Going back to a message keeps the files as they were before: Undo files in the message that follows, or `kaji session rewind <id> --undo` later, brings back what you or another session had changed since.
- Undo keeps working in the message box after Kaji itself changed its text.
- Find in a conversation goes back through all of it until something matches, instead of only through what is loaded.

### Workspaces and projects

- On a Mac, Kaji Studio starts with the floors, the progress and the look you had in Kaji.

- After a merge the worktree stays while something goes on in it or is planned there, such as subagents in the background, a message for later, a schedule or a second open pull request, and a workspace that you take back stays too.
- Labels, projects, automations and waiting messages no longer disappear for a while when they change at the moment the app reads its lists again.
- When a pull request is merged, Kaji removes its worktree and branch and archives its sessions by itself, also if this was switched off before; it keeps a worktree with unsaved work and says why, and Settings can switch it off.
- When the worktree of a new task cannot be made, one press starts the task in the project's folder instead.
- Add project > GitHub signs a computer in to GitHub, lists and searches your repositories and imports one into a folder that Kaji chooses; `kaji project import`, `repos` and `github login` do the same on the command line, and `kaji project sync` brings a project to another connected computer.
- The button at the top right of a workspace offers only what delivers the work: a waiting request is answered in its card, which Command+G or Ctrl+G goes to, and a running session is stopped from the message box.
- Sidebar and inbox search now accepts multiple words, accents and agent identity fields consistently across desktop, phone and remote-host workspaces.
- New work in a folder that holds several repositories can have a worktree of its own too: Kaji makes one of every repository, all on one new branch, with copies of the files beside them.
- Workspaces at work keep their places in the sidebar and on Home: the one that started last is on top.
- A worktree that you open again while its archived workspace is still being cleaned up stays, instead of being deleted under you.
- When a new workspace is ready while you already fill in the next one, your text stays, and a notice opens the finished one.
- The open workspace keeps its state in the sidebar, selected workspaces carry a check, and a project is titled as you named it.
- Workspace cleanup recognises work that was squash or rebase merged, and removes its worktree and branch instead of keeping them for review.
- A worktree that holds another repository with changes or commits that are nowhere else is no longer removed without asking, also when that repository lies in an ignored folder.
- Sessions that start at the same moment no longer fail because git was still adding the worktree of another one.
- A shortcut you choose in Settings > Shortcuts opens a small panel over any app to start a task, without leaving what you are doing.
- When a session works in another worktree than its own, its conversation says so and opens that worktree as a workspace.
- A merged pull request no longer archives its workspace while a session or a terminal still works there, or when you pinned it; the daily cleanup takes it later.
- A name, label or archive that you change while Kaji sets a base branch, adopts an arena winner or restores a worktree is kept.
- New worktrees can go to a folder you choose, also on another disk, instead of beside their repository: Settings > Worktrees & cleanup, or `kaji daemon config set worktrees.root`.
- Rest the pointer on a workspace in the sidebar to see its whole title, its state, model and branch, and the last reply.
- The sidebar lists every other computer with its workspaces under its name, which folds them, and the + beside it starts a workspace there.
- Lists of sessions say whether one is done, waits for an answer or waits for you to go on, and finished sessions no longer count as active.
- Sessions that have been done for a day are archived by themselves and stay searchable; one with changes that are not committed, pushed or merged stays and says why, and `kaji daemon config set archive_finished_after off` switches this off.
- A project without a worktree setup command is offered the one that installs its dependencies, read from its lockfiles; one press fills it in.
- An archived chat can be brought back with Undo for a few seconds, with what you had written in it, and on a phone a swipe past half of a row archives the workspace or marks it done at once.
- A workspace can span further folders: add one in the file tree or with `kaji workspace folder add`, and its files are opened, searched and worked on by sessions like those of the project.
- Projects, boards, secrets, MCP servers, bots and groups keep what you are writing when the host refreshes, and never carry it over to another project, board, bot or group.
- Removing a project asks first and says what is lost: its settings, secrets and MCP servers. Its files stay on disk.

### Files and Git

- A quiet mark in the workspace list shows where commits are not merged yet, also after a squash or rebase merge, and its tooltip and the card beside the row say how many and into which branch.
- PDF, Word and PowerPoint files open in the desktop and phone apps as the pages and slides they are, with search, zoom, an outline and passwords for PDFs; the pencil at the top right edits an Office document as before, and the eye shows a workbook with its charts.
- Long lines can wrap: one switch, in the bar of the file editor and of the Review pane, wraps them in files and diffs alike, keeps your place and what you can undo, and is remembered.
- Replace All in the file editor replaces every match, also past the first 10,000, and long lines of very large files scroll to their end.
- A file or folder you delete in the file list goes to the trash of its computer, with an Undo right after, and `kaji file delete` does the same unless you pass `--permanent`.
- Saving a file that is a link, such as a CLAUDE.md that leads to AGENTS.md, changes the file it leads to and keeps the link.
- A pull request's checks include the statuses of services such as Vercel or CircleCI, and a worktree with new files counts as changed even when your Git settings hide them.
- The file list, and a conversation on a phone, open the changes of the workspace even when only pictures or other files without lines changed.
- An open file that could not be read when you came back to a workspace keeps its tab and is read again later.
- When checks fail on a pull request that a session opened, or that you opened from its workspace, the session hears of them once per run and stops after three failed runs in a row; Settings > General switches this off.
- In a workspace on a plain folder you choose which of its git repositories Changes, Git and the header work with, and each action stays in the repository it was started in.
- A file reference in a reply opens at the line, column or range it names, and a right click on it opens the file in another editor, shows it in the files or copies it.
- A workspace on a plain folder with several git repositories below it lists them with their branches and changes instead of saying that it is not a git repository, and `kaji checkout repositories` does the same.
- Select text in an open file or a rendered Markdown document and press Quote to add it to your message, with the path and lines it came from.
- CSV and TSV files open as a table, with their text one press away under Source.
- Files and folders dropped on the file list are copied into the folder under the pointer, also on another computer; nothing there is replaced, and what did not arrive can be tried again.
- The find bar of an open file marks the matches and goes from one to the next with Return and Shift+Return, Replace changes the one you are at, and undo takes it back.
- An open file comes back at the lines where you left it, and undo no longer takes back in one file what you typed in another.
- Files shows PDFs, plays videos and sounds, and lists what a zip archive holds, also for large files on another computer.
- A Markdown file with several headings shows its outline beside the text, or from its menu on a phone, and links to a heading of the same file go there.
- "Files of this session" in a session's menu, and `kaji session files`, list what the session wrote or edited, also in a folder without git; press a file to open it.
- Above the files of a change, a line says how many of its lines are code, tests, generated files and documents.
- Drag a file or folder from the file list, an editor tab or a reply to the desktop, a mail or another app, or onto the message box to attach it, when its workspace is on this computer.
- In a short window the Review tab keeps its room for the diff: the comments fold to one line under it, which opens them.
- The daemon's process number shows as a whole number, and a folder with several repositories no longer offers a Push that does nothing.
- A change of thousands of files opens, scrolls and hides its tests at once, on the desktop and on the phone, without the long wait of before.
- The keys for the next and the previous change stop at every change again in a review of more than 12 files, where they could pass over files that were off the screen.
- An open file or diff keeps its place when you change the code size, and the demo workspace opens on a busy computer too.
- Files open in a workspace are up to date when you return to it, and one with unsaved edits says that it changed on disk.
- The panel under the commit graph is always about the commit you picked: it no longer shows the files of the one before, and offers to try again when a commit cannot be read.
- A review comment you have not saved yet is still there when you come back from the chat or another workspace.
- A folder in the file list that cannot be read stays open and offers to try again, instead of closing without a word.
- Files and folders move within the file tree: drag one onto a folder, or use Cut and Paste in its menu; open files stay open with what you typed, and Undo brings them back.
- Undo after deleting a file takes back exactly that deletion, also when another one came after it, and brings back what you had typed and not saved.
- The header switches Changes and Git to the repository of a further folder of the workspace, and back.
- All folders of the file tree and all projects of the sidebar can be collapsed at once, and the menu of a file also copies its absolute path.

### Terminal

- A script that keeps running while the daemon is updated stays in the list and can be stopped; after several updates in a row it sometimes looked as if it had ended.
- Text selected in a terminal can be quoted in your message, from the terminal's menu or with the Quote button.
- A program in a terminal gets one answer when it asks about the cursor or what the terminal can do, also with two apps on that terminal or none.
- Closing a terminal that still runs something asks first and names the program.
- Terminals show the pictures of programs that print them as Sixel or for iTerm2, such as `chafa`, `img2sixel` and `imgcat`.
- A terminal that prints faster than the connection can carry no longer cuts off the computer: it catches up with its current screen, while chat and Git go on.
- Terminals can keep faint text readable: Settings > Appearance > Terminal has a minimum contrast, which is off at first and also comes along when you import the look of Ghostty.
- Lines and pictures that programs draw in a terminal show in one piece, without a grid of seams.

### Browser

- A click, key press or other browser action that got no answer in time is no longer offered to a session as safe to try again, Claude Code in a terminal shows "needs input" while it waits for a permission, terminal activity also works where the program is called `kaji-cli`, and `kaji --host ssh://user@server` connects.
- Pages and ports opened through a connected computer keep loading after many downloads or uploads were cut off, instead of stopping until you reconnect.
- The browser console shows what the page logs and its errors, counts the errors on its button, and adds them to your message.
- Pages and HTML previews that set no background of their own are readable in the dark theme, as they stand on white like in any browser.
- A `localhost` link in a reply, a document or a terminal of another computer opens the page of that computer in Kaji's browser, the menu of a web link offers both browsers, and in Kaji's browser links for a new window get a tab and downloads go to your downloads folder.
- The browser can keep several accounts of one site apart: its new profile button gives a tab sign-ins of its own, signs out of all sites in one profile, or deletes a profile with its cookies.
- While a session uses the browser, its conversation stays on screen and a small view in the corner shows the page; press it to open the browser there.
- On Android a web page that gives one file after another has to ask first, as on other devices.
- When a page cannot be loaded, Kaji's browser says why and offers to try again, and the session that opened it is told at once instead of going on with the page before.
- The browser offers the pages you were at under its address as you type; the arrow keys pick one, and each can be forgotten.
- In the browser, Command+L or Ctrl+L goes to the address, Command+R or Ctrl+R reloads the page, and a tab shows the title of its page.
- Going to another pane or another tab no longer loads the page in the browser again: the pages seen last stay as they are for 20 minutes, and the others give their memory back until you return to them.
- The browser opens the web servers that run on a paired computer, on a phone too, if the device was paired with owner access.
- A port opened from Scripts or a workspace's list of ports loads in the browser tab that is already there.
- When an app closes or loses its connection, a dictation it was just starting ends too, and sessions are no longer offered the browser of an app that is gone.
- Text selected in a page of the browser can be quoted in your message with the Quote button; the session learns which page it is from.
- A tap on "Go" in the browser opens the address you typed on a touch screen as well, instead of the page that was open.
- On Linux a page of the browser also loads while it is out of sight.

### Phone

- On a phone, drawings of an agent are readable, notes no longer cover the text field, a refused microphone says so in words, and the home screen names your conversations as the app does.
- On a phone, no conversation moves while your finger is on the list or right after you scrolled it, so a tap opens the one you aimed at.
- On a phone, pull a reply to the left to quote it in your next message.
- Scroll up in a long conversation on a phone and a new button lists your own messages, each of which leads back to its turn.
- A phone lets you feel when the turn you are watching ends, and differently when it failed.
- Hold the icon of the phone app to start a conversation, to dictate one at once, or to open the session that waits for you.
- On an iPad and an unfolded phone, the lists stay on the left while a conversation, a computer or a page of Settings opens beside them; turning or folding keeps your draft and your place.
- On phones, a new page in the header of Control lists every session of all your computers, sorted into Running, Needs input, Done, Failed and Archived, and a tap on a session's ID copies it.
- On phones, the new Hosts tab shows the load of every computer and starts a session on the one you pick, and the bell in Control opens one page for notifications and push addresses.
- Phone message copy now matches the readable assistant reply shown on screen while keeping user prompts verbatim.
- On phones, the message field of a conversation shows again while you are not writing in it.
- On phones, a conversation also shows where it stands after a break, a rule it proposes for the project and in your language when it tries again, and "Always allow" can cover one command instead of the whole tool.
- Sending from a phone includes the word the keyboard is still composing, and quick replies speak the app's language and ask before they replace a draft.
- On a phone, the "Running" filter of the Control tab comes back as soon as the computer answers again; it stayed away after a short break in the connection.
- A phone that registers for notifications while one is being sent gets the next ones too; it could stay without any until the daemon started again.
- A notification that starts the app, or that belongs to another of your computers, opens its conversation once that computer answers.
- "Send to a new session" on a phone starts a new session with the message, set up like the one on screen, instead of giving it to that one.
- Each open question of a form has its own field, and a question with options also takes an answer in your own words.
- A new conversation can be sent while the keyboard is up on a phone held sideways, where a key now puts the keyboard away.
- The files a message names keep their names in its actions, however long their folder is.
- Back closes the find bar of a file or a terminal first, and the next file opens without it.
- The menu of a workspace no longer offers window and tab commands.
- Screen readers say the folder and state of files, subagents, scripts and folder suggestions, and TalkBack says which workspaces are picked while several are being edited.
- The settings and their search offer only what a phone has, without the chat display, the chat outline and "Press Enter to send".
- The settings search finds the voice endpoints and the daemon's details by their names in Japanese and Chinese.
- The Home Screen widget starts a new conversation too, and no longer only opens Kaji while nothing runs.
- When your phone has closed Kaji in the background, it opens again on the conversation you left within the last hour.
- On a phone, hold Send to send a message later; what waits stands at the end of the conversation with its time, to send now, edit or withdraw.
- The phone moves a session to another computer, starts a loop or a side chat from a menu, marks commits that are not merged yet, and comes back to the conversation also when its changes or a file lay over it.
- On the phone you can change a message you sent or send it again, draw on a picture before it goes out, and quote lines you select in a file.
- Allow once and Deny on a notification also work after the phone ended the app or you restarted it, and Kaji says when an answer from a notification came too late.

### Remote desktop

- In the remote desktop on a phone, two fingers that slide side by side scroll what is under them, also while the picture is zoomed in.
- The remote desktop can stay sharp on a slow connection: with the new switch at the top right, the other computer sends fewer pictures instead of blurry ones.
- While you control a Mac from another device, the new switch at the top right darkens the Mac's own screens so nobody in front of it can watch; holding Esc there brings them back.
- The key bar of the remote desktop on a phone has the usual shortcuts, function keys behind fn, and modifiers that stay held after a second tap; the computer's sound can be turned off at the top right.
- When a computer cannot encode video, the remote desktop goes on with single pictures instead of ending with an error.
- The remote desktop can use less data: with the new switch at the top right, the other computer sends fewer pictures at a third of the bit rate.
- The remote desktop on a phone or tablet can take the whole screen; a button in the corner brings the bars back.
- On an iPhone, what is copied at the computer you control can be taken over with a tap, and the phone's text or picture can be sent to the computer's clipboard.
- The remote desktop on a phone can use the screen as a trackpad: the finger moves the pointer instead of covering what it points at.
- When the connection to a computer breaks, the remote desktop keeps its last picture and connects again by itself, on the display it showed.
- In the remote desktop on a phone, a button gives the window in front on your Mac the shape of the phone's screen and shows it alone, large enough to read; it gets its place back afterwards.
- The computer no longer turns off its screen and locks itself while you only watch it over remote desktop.
- When remote desktop ends while you drag or hold a key, the computer lets go of the button and the key.
- Remote desktop also shows and operates the Android phones, tablets and emulators attached to the computer, and so can sessions that may use it.
- On a Mac with Xcode, remote desktop and the sessions that may use it also show and operate the iOS simulators that run.
- A locked Mac that you control from Kaji now asks for its password in the language of the app, with the user name filled in.
- When a locked Mac cannot be unlocked from Kaji because its Screen Sharing is off, the remote desktop says so and names the setting to turn on.
- The remote desktop starts the iOS simulators and Android emulators of the other computer from a menu at the top right, shows them and shuts them down again; `kaji simulator` does the same in a terminal.
- While the remote desktop shows a phone, tablet or simulator, a menu saves a screenshot, changes the volume and turns a simulator; `kaji simulator press` and `kaji simulator screenshot` do it in a terminal.

### Connected computers

- Settings > Daemon writes all projects, conversations, settings and saved keys to one encrypted file and brings such a file in on another computer; before it replaces anything it says when and by which Kaji the file was made, and the import can be undone.
- A daemon is one process again and updates itself in place, so running scripts now also go on with their output during an update; `kaji daemon update` and `kaji daemon rollback` replace the commands of `kaji cluster`.
- Kaji no longer comes for Windows: new releases have the desktop app for macOS and the command line for macOS and Linux.
- After one `kaji host credentials enable`, every computer that joins gets an EveryAPI token with a limit and deploy keys for its repositories by itself, and loses them when you remove it; `kaji host credentials` lists who has what.
- Phones, browsers and other computers connect to Kaji over the network once they are paired or with its password, so pair a device again if it is refused; `kaji host add` now takes the sign-in from a pairing link.
- The desktop app, Kaji Studio included, shows the daemon that runs on the computer by itself, so sessions and swarms started from the terminal or another computer appear in it at once; Settings > Daemon turns an app with a Kaji home of its own back to that.
- The status page of a daemon starts with the slots that are free right now next to everything else that runs on the computers, and every computer says in plain words what limits it and what to do; the control page names the resource a computer is short of.
- A computer you connect on one of your computers is now known to all of them, and removing it removes it from all of them; computers that need a password stay where you added them.
- On Linux, Kaji now also keeps a server without a desktop from going to sleep by itself when you reach it over SSH, and it no longer claims to keep the computer awake when the system refused or a desktop can still put it to sleep.
- Automatic placement goes to the least loaded computer that can take the work and says in one line why, a used-up GitHub API quota no longer keeps a computer from cloning the project, and the app shows how many more sessions fit on each computer now, whatever else keeps it busy.
- Automatic placement and swarms also use connected computers that do not have the project yet: the computer clones it first, with its own access to the repository.
- Every daemon serves a web page at `/status` that shows the live state of itself and all computers it is connected to.
- The `/status` page charts the last half hour of each computer, says with numbers why one gets no automatic tasks, and can be filtered, sorted and searched in light and dark, on a phone too.
- A computer with a CPU or memory limit of 10% or less takes automatic tasks again after it once reached that limit.
- Settings > Hosts says whether each computer gets the next automatic task or what holds it back, and drains, updates or rolls back its daemon.
- A new window opens on the computer you are looking at also when that needs a token or SSH.
- Adding an SSH host keeps the dialog open until the host is connected, says why it is not, and installs Kaji there when it is missing.
- Automatic placement no longer takes idle computers for busy after a burst of work, and a task waits up to five minutes for a computer whose CPU is busy instead of failing after 30 seconds.
- A message that waits for a computer goes out as soon as that computer is back, whichever one the phone shows, and its conversation says that it waits.
- Switching to a computer that does not answer no longer shows the last one's conversations as its own, and a message written there no longer gets lost.
- A phone reaches your other computers also while the one it shows is away, instead of calling them all offline.
- A computer that goes to sleep or drops off the network shows as offline within a minute, and since when it stopped answering, not since it connected.
- A conversation that is up to date after a reconnect no longer says that its history could not be refreshed.
- Starting a Tailscale tunnel before Funnel is allowed says so and names the page that allows it, instead of showing that page as the public address.
- After the computer wakes up, changes its network, or the app comes back on a phone, dead connections are noticed and dialed again within seconds.
- On a slow connection, the lists of a computer are read again until they arrive, and messages that wait for it are sent then.
- Settings asks before it removes a computer or revokes access, and says so when a removal fails.
- Moving a session to another computer goes on when the connection between the two drops for a moment during the import, instead of ending as failed although the session arrived.
- Passwords, tokens and keys go only to the computer or MCP server you saved them for, also when it leads to another address, and testing an MCP server leaves no process running.
- Diagnostics show why a computer does not answer, and the copied report has the reason as well.
- When two computers or projects have the same name, `kaji hub sync`, `kaji cloud` and a session that moves ask for the ID instead of taking the first one.

### Cloud and deploy

- Cloud nodes at AWS and Google Cloud come with Claude Code, Codex, Antigravity and the tools of the project's language, signed in through EveryAPI with a token that belongs to the node alone and ends with it.
- A cloud machine takes work only once an agent works on it, gets GitHub keys of its own that end with it, and `kaji cloud list` says what it lacks; `--exclusive` keeps one for the work you give it yourself.
- Each cloud provider has its own daily budget, 30 USD unless you change it, which `kaji cloud list` shows; Google Cloud nodes now show their price for small shared-core machines too, start in Tokyo by default and can use images of your own.
- The new Deploy tab deploys a workspace to Kubernetes, Fly.io, Railway or your own Docker server, and shows every change before it is made.
- Deploys also work with Argo CD, can take over an app that something else created, run a command such as a database migration before a new version starts, and set the start command and the name of the app for each target; two deploys to one Docker server at the same time no longer make one of the apps unreachable.
- The Deploy tab picks up a deploy that is still running after you quit and reopen the app, or that was started elsewhere: it shows the progress from the beginning and can stop it.
- After you approve machine types and a daily budget once with `kaji cloud pool enable`, Kaji creates cloud machines by itself when no computer has room, shares them between sessions, stops at the budget and destroys them when they are idle.
- `kaji cloud` creates machines at AWS, Google Cloud, Azure, Alibaba Cloud, Tencent Cloud or Volcengine once you accept the price, lets placement put work on them, and destroys them when they are idle.
- The Cloudflare console opens from More, the command center or Settings > Integrations with an API token, which stays in the keychain of this device; leaving it asks first when something there is not saved.
- An idle cloud machine is no longer kept, and paid for, because of loose files and tool settings in its home folder.
- A cloud computer whose order took minutes to go through is found and used, or destroyed if it failed, instead of being left running.

### Control center

- Sessions that were given their work read, fetch and run tests without waiting for you, unless `auto_approve` is off; everything else is sent to the control center's webhook at once with the exact request and the commands that allow or deny it.
- Sessions that were given their work push their branch and open a pull request without asking; when one still asks only that, the control center answers and records it, and real decisions wait for you as before.
- `kaji control receive install` keeps the events of a control center in a file, each one once and over restarts of either side, and the events now say what came out of a finished session, what fills a disk that runs low, what a cloud node has cost, and when access was given or taken back.
- The control center and the event webhook also push when a pull request gets a conflict and when a `kaji rollout` is done or failed, report a low disk at once and a pull request within seconds of the end of the turn that changed it, keep events for a receiver that is away and over a restart of the daemon, and `kaji control test` sends a sample to check the receiver.
- The control center and the event webhook also push when a pull request can be merged again after a conflict, falls behind its base branch, leaves draft or gets a review with its comments, and when a restart cut off the prompt of a session, and a low disk comes with the space that is left.
- The control center pushes a pull request that was opened or merged to its webhook within seconds, also without a webhook at GitHub.
- The control center also reports new, changed and archived sessions, permissions, swarms, waiting work, cloud nodes and their budgets, agents that stop working, updates, errors in `config.yaml` and sign-ins that end, each with one plain sentence, and `kaji control digest` answers for all of it at once, so whoever manages the work never has to poll.
- `kaji control digest`, `kaji control status` and the digest sent to the webhook show the tasks of all hosts that `kaji tasks list` knows, not only those registered under a key.
- The control center and the event webhook report within about half a minute when a pull request in a GitHub repository of your sessions is opened, merged or closed, asks for a review or fails its checks, with the session it belongs to; `pull_request_events` in `config.yaml` sets it per repository.
- Sessions now report what they are doing, how far they are and what they need from you; `kaji control sessions` shows it for every session on every computer together with its branch, pull request and tests, and the control center says when one makes no progress for 30 minutes.
- The control center follows a new version of Kaji from the merge to every computer: it reports when the build starts or fails, when the release is out, each computer that runs it or goes back, and when its pull requests are live everywhere.
- GitHub can now deliver pull request events to the control center itself through a signed webhook, set with `pull_request_events.webhook`, so they arrive at once and without polling; a new event tells when all checks of a pull request passed.
- The control center reports a session that has waited 10 minutes for an answer, shows how long each one waits, tells when a pull request is merged, and no longer reports short changes of a computer's load or a digest without news.
- One daemon can be the control center of your computers: it reports sessions that finish, fail or need an answer to a webhook, sends a regular digest, and `kaji control` gives each task to one session only.
- The control center and the `/status` page open on a phone over the LAN or Tailscale: set `control_center.listen`, then scan the QR code of `kaji control link`, which signs the phone in to read and nothing more.

### Bots and automation

- A schedule can now run once at a set time, such as tomorrow at 9:00, and every schedule can stop runs that take longer than a time limit; `kaji schedule create --at 09:00 --time-limit 45m` does the same on the command line.
- A schedule with a webhook lists its latest deliveries and why one was refused or started nothing, sends itself a test, and takes deliveries of Stripe, Slack and every sender of Standard Webhooks; `kaji schedule hooks` does the same with `--log`, `--test` and `--set-secret`.
- A board can be kept in step with a GitHub project, in its settings or with `kaji board project set`: planned items become cards, and a move on either side moves the other; what somebody outside the repository wrote waits for you even with auto-run on.
- A workflow run goes on after a restart however many runs came after it, delay and parallel steps finish as they should, and canceling a run also stops what its shell commands started.
- An issue in the PR tab's list goes on the project's board with one press, as a card that links back to it; `kaji board add --issue` does the same, and an issue that is on the board already is not added twice.
- A bot can no longer give a bot it creates more permissions than it has itself.
- One damaged record no longer hides all your schedules, boards or plugins: the others are listed, and the daemon log names the damaged one.
- Deleting a workflow also removes its run history, and a run that was still queued ends as canceled.
- Bots in a group answer every message, also when several arrive while a bot is still writing or the daemon restarts meanwhile, and no longer post an earlier reply again.
- The studio reads the whole report of an employee who worked for a long time, instead of stopping the assignment because no report came back.
- A bot in Slack answers a message once, and people who may not ask it no longer make Slack stop its events.
- Notes that several bots write to a memory at the same moment are all kept, and importing a bot keeps notes of the same name and notes with names in any script.
- Bots in Telegram, Discord, Feishu, Lark and DingTalk also read the photos, files and voice messages people send them, and can send pictures and files back; voice messages need speech to text set up on that computer, except in DingTalk.
- A bot can also answer in Feishu, Lark and DingTalk: give it the ID and the secret of an app made in their developer console, in the bot’s settings or with `kaji bots connector add`.
- Bots in chat services hold their allow list more strictly, keep what strangers write apart from their instructions, and answer again after you change their token or service.
- A board that starts its cards by itself can rest at the hours you set in its settings, such as `22-6`; what runs goes on, and you can still start a card yourself. `kaji board autorun --pause` does the same.
- A board can follow the issues of its repository on GitHub, GitLab or Gitea: open issues become cards that go to done and come back with them; if you allow it in the board's settings, a card that is done closes its issue and a card can open one, and it says so before. `kaji board issues` does the same.
- Shell steps of a workflow take the values of variables, webhooks and earlier steps only as values, never as part of the command, and a bot takes each GitHub and Linear event once.
- A bot that chooses to stay silent no longer posts "[PASS]" or "NO_REPLY" into a group or a chat, alone or beside its answer.
- `/loop 10m Check the deploy` repeats a prompt in a session with any agent until a number of runs, a time or a condition such as "the deploy is live", with its progress and Stop above the message box, and `kaji loop` does the same from the terminal.
- A schedule can start its sessions from a session profile, with its instructions and MCP servers, in the schedule form or with `kaji schedule create --profile`.
- Saving a schedule, workflow or bot group twice by accident creates one, and what the host refuses stays in the form with the reason.
- Topics, skills, rules and tasks for a bot that the host refuses keep their text, and the memory of a bot or group can be edited once it has been read, with the reason shown when that fails.
- A broadcast from the control room of Kaji Studio reaches every mission instead of only the first, and a command that the host refuses goes back into its field.

### Command line

- On a Mac, `kaji ui screenshot` needs no Screen Recording permission any more, also over SSH and after updates, and the other `kaji ui` commands ask once for Kaji itself instead of for the command.
- `kaji ui tree` and `kaji ui wait` also work while the screen of the Mac is locked, and the commands that cannot work then say so.
- `kaji rollout` brings a merge to your computers minutes sooner: it builds only for the platforms your computers have, or those in `rollout.platforms`, runs the tests at the same time, skips them when a merge changes nothing they reach, and logs how long each took.
- `kaji demo` always starts with its sample work; it sometimes showed none.
- `kaji demo` no longer reads or shows the usage of the accounts signed in on your computer.
- On macOS and Linux, the `kaji` command in `~/.local/bin` becomes the daemon's version each time the daemon is updated or starts, `kaji --version` works, and when the versions still differ one line says which command makes them the same.
- `kaji` without a command welcomes you with KAJI in big colorful letters, the state of the daemon, how busy each of your computers is, which agents are ready and the commands to start with, and never hangs; commands say in plain words when the daemon does not answer instead of waiting forever, and the settings of earlier versions are taken over by themselves.
- `kaji run --on auto` says what the work waits for, and goes on when an update replaces the daemon in the meantime instead of ending without a word.
- `kaji plugin update`, `kaji workspace cleanup run`, `kaji hub status` and `kaji ssh-tunnel` end with an error when their work failed, instead of reporting success.
- `kaji session move`, `kaji mirror`, `kaji creation status --follow` and `kaji file watch` end with an error when they lose the daemon, and `kaji permit` answers a request only when the ID you give names exactly one.
- `kaji open` on a folder that is already open goes back to its workspace instead of adding another one.
- After the daemon updates itself, the installed `kaji` command runs as the same version, and `kaji daemon status` shows one version instead of two.
- `kaji rollout` builds every merge to Kaji's main branch on your computer and brings it to all your computers, directly or through a Cloudflare R2 bucket or a GitHub release, one after the other, going back where it does not work.
- The daemon copies its database once a day while it changes, and `kaji daemon backup` lists, makes and restores copies.
- `kaji session export` prints a whole conversation as Markdown or JSON.
- `kaji rollout --target github` publishes builds of Kaji's repository as numbered releases, such as v0.2.0.171, and marks them as the latest once they work on your computers, instead of adding development prereleases.
- `kaji rollout` brings a release to your computers directly from the one that built it, and uploads it to GitHub only after it worked on them, in the background, so that a slow upload delays no later version.
- `kaji rollout` runs the tests of the backend and the CLI before it publishes a release, and publishes nothing when one fails.
- `kaji rollout --target release` publishes the local build as the next official release once it works on your computers, and a rollout finds Kaji on a host wherever it is installed, not only in `~/.kaji/bin`.
- `kaji daemon export` writes everything Kaji keeps, with your keys, to one file encrypted with a password, and `kaji daemon import` brings it in on another computer; the replaced data is kept and `--undo` brings it back.
- Stopping `kaji daemon import` or `export` no longer leaves an unpacked copy of your data and keys behind, and the scripts of a bot stay executable on the other computer.
- An import with `kaji daemon import` that is cut short, as by a power failure, is taken back at the next start, and it waits until no agent works any more.

### Settings and speed

- What's new begins with a few highlights and folds everything else under headings with their number of entries.
- The 3D campus and office need far less memory: the pictures on the figures and the furniture are as large as the camera can show, not larger.
- The 3D campus no longer keeps the furniture and the staff of the office in memory while you are outside.
- The shadows of the 3D office take 100 MB less graphics memory and look the same.
- The desktop web app can open the plaza without running out of memory during startup.
- Kaji frees disk space by itself, every few hours and when the disk runs low: old versions of its daemon, worktrees of workspaces archived a week ago without unsaved work, build caches over 20 GB and leftover temporary files; `kaji gc --dry-run` shows what would go.
- Old versions of the daemon and build caches over their limit now go within half an hour also on a busy computer, and a cleaning that an update interrupts is done again instead of being put off for hours.
- A disk that fills up now gets space from build caches used as recently as half an hour ago.
- Kaji shows its current winged K everywhere in the phone and desktop apps, also as the app icon on Linux and in the tray; the old "Classic" Dock icon is gone.
- On Linux, a connection to Kaji on the same computer no longer slows to a crawl now and then while a long chat loads.
- Settings > Profiles & Skills and Settings > Access show the skills and the devices of the host you switch to, instead of those of the one before.
- A page of Settings opens at its top, also after you scrolled down another one.
- Settings > Daemon takes a proxy that sessions, terminals and Kaji itself reach the internet through; its password stays sealed on the host.
- The "Orbit arcade" model can be built with newer versions of Kiln too.
- A daemon with many or large workspaces on a Mac no longer runs out of files and stops answering.
- The Usage window has a History tab with the tokens and spend of past turns by day, model and project, deleted sessions included; `kaji usage history` shows the same, and total tokens now count every turn from this version on.
- Settings > General can start Kaji when you log in to your computer.
- Appearance has a code font for files, diffs, code in replies and terminals, and a wide or full width for conversations; the file editor now also follows the code size.
- On Linux text after a tab stands in its column and words that are too long for their box break, and holding Escape closes only the dialog on top.
- The lists of code and terminal fonts no longer offer fonts without letters, such as emoji fonts.
- Icon buttons ease into their hover and pressed colors like the other buttons again.
- Settings show the values of the selected host and keep edits for one host from being saved on another; until a host has answered they show a dash and say why.
- The sidebar, the file list and a conversation keep only the glow and small stars of the chart behind their text, and the row the keyboard is on no longer has a cut-off ring around the whole list.
- The switches of an open workspace's panels no longer look like the button to press: an open one is teal with a gold rim, like the open tool in the row below.
- The usage page and the breakdown of the context window write token counts and costs short, such as 12.4k and $0.02, and the Chinese interface uses one word for each thing.
- Kaji gives back the memory that opening the 3D office takes, about 4 GB on a Mac, as soon as the office is on the screen.
- Kaji loads the 3D office only when its window can be seen, so it stays small when it starts behind a locked screen.
- The 3D office needs about 0.7 GB less graphics memory, and its models are 11 MB smaller.
- Settings > Appearance > Interface size takes effect, on phones and tablets too: 13 to 16 points scale the text of every window at once, on top of the text size of your system, while the file editor, terminals and a computer's diffs keep the Code size.
- Settings > Daemon tests the proxy: whether it works, how long an answer takes and from which address requests leave; `kaji daemon proxy-test` does the same.
- Settings > Daemon > Storage and `kaji daemon storage` show how much room Kaji takes on a computer and for what, and give back what deleted sessions left unused in the database.
- Kaji lets the display turn off again: the campus, the office, the city, the beach and the canvas of a swarm kept it on for as long as they were open, on a phone too.
- An open Kaji uses less of the processor: the portrait beside a page comes to rest after two seconds, and scenes slow down after a minute with nobody at the computer, stand still after five, and take less work for each frame they draw.
- The cleaning by itself also keeps a worktree in which a program still runs, one that another workspace uses, changes that Git was told not to show, and a branch whose commits are nowhere else.

## 0.1.1 - 2026-12-25

What changed since the first release.

- Running turns go on through a restart or an upgrade of the daemon.
- Kaji has an agent of its own that needs no other program, only a model service.
- The models of a service you just saved for that agent stay listed.
- The phone app is rebuilt around conversations.
- On phones, a short vertical swipe in an empty composer recalls the previous or next sent message.
- Remote desktops are shown as video, on iPhone and iPad too.
- An optional desktop pet shows what your agents are doing.

### Agents

- Kaji's own agent works with any service that speaks the OpenAI or Anthropic API, such as a gateway or a local server.
- Claude Code's replies appear while they are written.
- An agent profile takes effect in full: its instructions, model, mode and tools reach every new agent started with it, from the app, the command line or another agent.
- A subagent runs on its caller's provider, model and thinking level unless told otherwise, and gets the same task rules.
- A message sent into a running turn that the agent did not read goes out with its next turn.
- A session that cannot decide can ask an advisor, a stronger model that reads its conversation and the code, or several at once to compare what Claude, GPT and Gemini say; the "Advisor", "GPT Advisor" and "Gemini Advisor" profiles set their models.
- The composer can choose one model for all subagents, and "Task instructions" shows what a subagent was told.
- The sidebar and the conversation show how long an agent's turn has run.
- The workspace list, the phone and `kaji ls` show live whether a session is writing code, running tests, compiling, waiting or idle, and `kaji ls --watch` keeps the list up to date.
- Workspaces in the sidebar no longer change places each time a session turns to something else.
- A turn names its agent once, news from other agents is one plain line, and pictures you sent show as thumbnails.
- A turn that ends while you read back stays unfolded until you are at the end again.
- A session that archives a workspace stops what runs in it and leaves a worktree with unsaved work to you, and the scripts it starts get the same port and variables as yours.
- The steps an agent works on stay open until its turn ends.
- `/swarm` splits a task among parallel workers, each in its own worktree on the least loaded of your computers, and brings their results back into the conversation. The number of workers follows the work and how busy the computers are.
- A swarm can paint a picture together: open Canvas in its workspace to watch every worker's pointer draw, live.
- Agents that work on the same thing can take turns with locks, and several finished agents are reported in one message.
- A picture or a file can be sent without a message.
- Files you send to a session stay out of Git, so they are not committed with its changes and do not keep a worktree from being archived.
- Files with very long names can be sent to a session.
- An agent is no longer woken for what it already knows, and a worker still running after a restart is no longer lost.
- A session whose subagents still run in the background keeps the computer awake, holds back an update that waits for idle, and counts when you quit.
- An agent that waits for other agents or for a lock no longer counts as finished, so its notification comes when there is something to look at.
- Codex keeps its own instructions beside Kaji's.
- A conversation that is still loading no longer looks empty.
- When Claude Code refuses full access because Kaji runs as root, the error says how to go on.
- An agent program that quits early fails its turn with the reason it gave, `kaji ls` shows why a session failed, and a compaction that hangs is stopped like any other stuck turn.
- Claude models are offered as Opus, Fable, Sonnet and Haiku, and your installed Claude Code picks the version, so the list no longer goes out of date.
- Claude Code, Codex and Antigravity can run through EveryAPI: with its command line tool installed and signed in, pick them like any other agent.

### Files, review and Git

- The file list shows the right Git marks, for renames and new folders too, and joins folders that hold only one folder.
- Renaming a file no longer replaces another file of that name.
- The review shows every changed file, or says why it does not and offers to load it.
- The file list follows every file that comes and goes, in folders without Git and for ignored files too.
- Going to another workspace clears the changes and the branch of the one you left at once, and changes that could not be read say why instead of counting as none.
- The review compares the two versions of a changed image, and the Markdown preview shows pictures and opens links.
- New worktrees start from the latest state of the base branch on origin.
- A worktree of a large repository has the time it needs, and one that cannot be created says why.
- The commit graph goes back to the first commit and can show all branches.
- A commit lists its files as a tree, with the changes and the whole text of each.
- The desktop has a Repository view with staging by line, blame, conflicts, interactive rebase and bisect.
- Merging into the base branch refuses while that branch's folder has uncommitted changes or an unfinished operation, and a merge that fails is undone in full.
- Creating a branch or stashing during an unfinished merge is refused instead of dropping the merge.
- Discarding a file whose name has brackets, such as `[id].tsx`, no longer touches other files.
- An arena keeps its other entries when the chosen one has nothing to merge, and starts only in a Git repository.
- Pull says how many commits it brings, checked when the Git pane opens.
- Cloning a private GitHub repository uses the account of `gh`, a clone that fails says why and leaves nothing behind, and a cloned or new project is ready for its first task.
- Kaji says that `gh` is missing or signed out before a pull request fails.
- The changes shown beside each workspace are current, and an archive that asked first can be undone as well.
- A file on another computer can be saved to this one.
- Excel, Word and PowerPoint files (.xlsx, .docx and .pptx) open in the editor, where you can change their cells and text and save them.
- A workspace whose worktree could not be removed says why and tries again when you ask, and the worktree's uncommitted changes are never deleted unasked.
- A force push is refused when it would remove commits you never took in, and removing a worktree asks first when its commits are on no branch.
- Variables written to `.env` live there alone, so later edits of the file count. Changing one leaves the other lines as they are, and a `.env` that cannot be read is not touched.
- In a design preview, links to a section of the page work instead of loading Kaji in its place, and a long file name no longer covers the toolbar.
- A design appears as soon as the session writes it and follows later edits, pages up to 16 MB can be previewed, and a turn that ends without its file says so and can be tried again.
- Design files are named after what they show, and the open one can be saved to your device from the file menu.
- The design pane can make a logo: it shows every concept at small sizes, in a Dock, a taskbar and on phones, and exports the icon files for macOS, iOS, Android, Windows and the web.

### Hosts

- Kaji installs itself over SSH on computers of another platform, and updates them when it connects.
- The app reaches a computer at home through your own AnyTLS server, without a VPN or another app.
- An older Kaji no longer replaces a newer daemon.
- An SSH host you connect to for the first time is no longer reported as having changed its key.
- A daemon that runs without the desktop app, on a Mac or Linux computer, installs new releases by itself while sessions, terminals and scripts go on.
- When such a daemon crashes, it is started again by itself, and sessions and terminals go on.
- The full output of a running script stays readable after the daemon updated itself.
- Settings shows the daemons of a computer with what each still runs, and updates, drains or rolls them back; `kaji cluster` does the same in a terminal.
- A session's ⋯ menu shows the worker process that runs it, with its version, what it does and its daemon; `kaji inspect` shows the same.
- The host menu marks each computer that waits for you, and Settings names the computer a switch changes.
- The desktop says why a computer does not answer and offers to try again.
- Linux runs the daemon and the command line; the desktop app is for macOS and Windows.
- Files sent to a remote computer show their progress, where they arrived, or why they failed.
- Asking for screen recording or accessibility opens the right list in System Settings, and Kaji notices when you allow it.
- `--home` reaches only the daemon of that Kaji home, and says so when none is running.
- `kaji demo` starts a host with sample work, for a look around from a phone or this computer.
- A phone says why a computer does not answer.
- Settings > Hosts shows every computer live: its state, CPU, memory and load, and the sessions and workers it runs.

### Command line

- `kaji checkout`, `kaji pr` and `kaji review` do what the Git pane does: stage, discard, commit, stash, pull, push, and open, answer and review pull requests.
- `kaji session` rewinds and forks a conversation, manages its queued messages and subagents, marks finished sessions as read, and marks the latest one of a workspace as unread; `kaji profile` creates and edits session profiles.
- `kaji file`, `kaji script` and `kaji machine` read and change a workspace's files, follow its scripts and show a computer's load and ports.
- `--on <host>` lets `kaji run`, `send`, `permit`, `question`, `checkout`, `pr`, `board`, `provider` and most other commands act on a connected computer, also one with a password, and `kaji host waiting` prints the command that answers each session.
- `kaji workspace` pins, colors and labels workspaces and sets their environment; `kaji board` edits whole boards, and `kaji arena` starts and settles an arena.
- `kaji run`, `kaji send` and board cards take pictures and other files with `--image` and `--file`, with or without text, and every session can now open them.
- `kaji workspace create --issue` starts a session on a GitHub, Linear or Jira issue in a worktree of its own.
- `kaji usage` shows every limit with the time it resets, and why and when a reading failed.
- `kaji bot group set` changes a group's members, lead and rules, and `kaji bot set` changes how often a bot looks around and tidies its memory.
- `kaji script logs --follow` keeps printing a script's output until it ends, and `kaji workspace setup-status` shows the output of a setup command that failed.
- `kaji workspace recovery` and `kaji workspace ls --all` say why an archived workspace's worktree is still there and how to try again.
- Restoring a workspace whose worktree was only partly deleted brings the missing files back and keeps the ones still there.
- `kaji daemon` and `kaji onboard` heed `$KAJI_HOST`, and what only works on this computer, such as `start`, `swap`, `config` and `set-password`, refuses to run for another one.
- `kaji daemon set-password` takes effect in the running daemon at once, the password is no longer lost when another setting is saved, and it can be read from a prompt.
- `kaji host` and `kaji hub status` no longer print the stored passwords, `kaji host add` completes an address such as `192.168.1.20:6767` and refuses what is none, and an unreachable host says why.
- `kaji workspace env`, `kaji secret` and `kaji plugin settings` no longer repeat a value in an error message.
- `kaji workspace env set` and `unset` running at the same time keep each other's variables.
- `kaji secret` refuses an empty `--project` or `--workspace` instead of acting on the whole daemon.
- `kaji hub sync` compares files by content, never deletes what it leaves out or writes through a link, copies large folders to another host in parts, and changes nothing when its source is missing or cannot be read, or the target cannot be written.
- `kaji wait`, `kaji run` and `kaji send` no longer return while a session waits for its subagents or a lock.
- `kaji run`, `kaji send`, `kaji wait` and `kaji session side-chat` exit with an error when the turn failed, was stopped or ran out of time. `kaji send` also ends with an error, not with the answer to another message, when its message was withdrawn from the queue.
- A worktree asked for outside a Git repository, and a workspace or a session for a folder that does not exist, are refused instead of working in the wrong place.
- `kaji run`, `kaji workspace create`, `kaji worktree create`, `kaji pr checkout` and `kaji arena` wait as long as a large repository needs for its worktree, and `kaji pr checkout --prompt` checks its agent before it creates anything.
- `kaji run` and `kaji workspace create` say so when a branch is in use elsewhere and the workspace gets a new one.
- `kaji run`, `kaji workspace create` and `kaji worktree create` refuse options that do not fit together, and a pull request number that is none, instead of ignoring them.
- A fork's pull request checked out with `--pr-number` or by a workflow gets no local files and runs no setup or scripts until you trust it, and a branch you already have is never overwritten.
- Five options that hid a global one have new names: `session move --to` and `session copy --to`, `mirror --from`, `hub sync --peer` and `tunnel expose --local-host`.
- `kaji session update` moves a session to another provider or model, and `--option key=value` on `kaji run`, `kaji session update` and `kaji profile` sets the options that `kaji provider models --options` lists.
- `kaji session goal show` and `kaji session inspect` show a session's goal, and `inspect` also its usage limit and background work.
- `kaji run`, `kaji schedule`, `kaji board` and `kaji arena` accept a model the provider runs without listing it, and refuse one it does not have before anything is created.
- `kaji bot`, `kaji board` and `kaji studio` refuse a provider or model that does not exist, and a bot that moves to another provider no longer keeps the old model.
- A relative path given to a `kaji` command means the folder in the current directory, also when that does not exist, and is refused for a daemon on another computer.
- The daemon can post to a webhook when a session starts, finishes, fails, needs an answer or turns idle and when the computer runs short of CPU, memory or disk; set it with `kaji daemon config set event_webhook.url`.

### Everything else

- The iPhone Lock Screen, an Android notification and a Home Screen widget show the agents that run, and can let you allow or deny a short command.
- A request that auto mode flagged can be allowed only in Kaji itself, not from a notification.
- Staging, stashing and switching branches in a large repository get the time they need, and closing Kaji or losing the connection meanwhile no longer leaves the repository locked or half changed.
- A workflow step whose session you stop fails, so the workflow no longer goes on with half an answer.
- Usage limits stay on show when a reading fails, with the reason and the time of the last one.
- Dictation keeps what you type meanwhile, and stops when you send or open another conversation.
- The terminal splits into nested panes.
- The terminal has its own font, colors and cursor under Settings > Appearance, and can take them from Ghostty, Kitty or Alacritty.
- A setting opened from the command palette stands out for a moment, a switch that is on no longer looks like a chosen row, and checkboxes are square.
- The workspace header runs the project and opens its page, and the workspace list marks each workspace with a running script.
- A broken `kaji.yaml` is reported with the line or the script at fault, and its `servicePort` and `healthUrl` take effect.
- A damaged record no longer keeps Kaji from starting, a damaged pairing key is reported instead of replaced, and an update keeps a copy of the database.
- Searching, copying or watching a folder that holds Kaji's own data no longer makes Kaji lose what it saves afterwards.
- Kaji Studio can be run from the command line and shows which computer it is connected to.
- Buttons and status words are easier to read, in light and in every dark variant.
- Crash reports can be sent to the developers. This is off until you turn it on.
- A dialog that opens right after you add an item no longer stays invisible while it blocks the window.

## 0.1.0 - 2026-12-02

The first release of Kaji, a native Go and NSGo port of Paseo for running and supervising coding agents on your own machines.

- Agents for Claude Code, Codex, OpenCode, ACP providers, plugins and a built-in demo, with permission prompts, queued prompts, rewind and fork.
- Workspaces with chat, terminal, editor, diff review, git and pull requests, an in-app browser and scripts, side by side in split panes.
- Fleet and Kanban supervision, the parallel worktree Arena, Agent Bots, and task integrations for GitHub Issues, Linear and Jira.
- Local and remote hosts over Tailscale, SSH or the local network, pairing by QR code, and the `kaji` command line.

### Workspace shell

- Sidebar grouping by project or status with collapsible sections, multi-select with bulk archive, rename and archive-project actions, and a warning before archiving a worktree with unpushed commits.
- Each workspace keeps its own panes, editor tabs, unsaved edits and composer draft, restored after a restart.
- Command center file search, agent model, mode and thinking controls, archived workspace search and tab commands.
- An add-project flow with host-side folder search, GitHub repository search for cloning, new folders, and suggestions from your agent history.
- First-run onboarding, rebindable keyboard shortcuts, dark theme variants, new windows and remembered window bounds.
