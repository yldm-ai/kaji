---
version: alpha
name: Kaji phone client
description: "A message app whose contacts work for you. Cool slate or near-white ground, surfaces lifted by colour instead of shadow, bars and controls on glass over them, the blue of the Kaji mark for what is yours and for the action that moves work forward, and orange for one thing only: this waits for you. People are round portraits, agents are square tiles."
---

# Kaji on phones

The design system of the apps for phones and tablets, of which `apps/companion` is the first. Its parts are in `apps/internal/ui/phone` and its colours in `apps/internal/ui/phone/palette/theme.go`; a page uses them and never its own sizes, colours or type styles. The desktop layout and its scene keep the theme they have.

The language follows a customer-messaging inbox: cool neutral ground, one blue, one orange. Neutrals lean to blue and never to brown or beige, which look dull on a screen full of text. No logo, name, copy or typeface of another product is used; text is in the system font.

All numbers are pt, for a 390x844 screen with a 47 status bar and a 34 home indicator.

## Rules

1. Activity shows what needs attention across computers. Workspaces keeps a stable place for each project and checkout. A decision appears in its conversation and at the top of Activity until answered.
2. What is yours is blue (`ink`): your bubbles, your decisions, compose, text actions. What waits for you is orange. Running is green, failed is rose with an x, an unread result is sky. No colour is decoration.
3. Shape tells a person (circle) from an agent (rounded square), the tile's colour tells the project and its mark the provider.
4. Status is a dot on the avatar and the words of the second line. No status pills, tinted rows, illustrations, scenes, gradients or ornaments; the one fade is the list's end under the drawn tab bar.
5. A tap never lands on a card that has just come up, a command that is not wholly visible can never be allowed, and the list never re-sorts under a finger.
6. No text explains the interface. A label, an error, a limit and a confirmation stay; a sentence that repeats what the layout says goes.
7. Drafts, scroll, the filter and held answers survive a tab change, an opened conversation and a lost connection. Nothing spins forever.
8. Everything holds at 320 wide in Japanese, English and Chinese.

## Colour

The app follows its Appearance setting, which is the system's look until the user picks one. Read colours through `phone.ColorsOf(cx)`.

| Token | Dark | Light | Accessor | Used for |
|---|---|---|---|---|
| ground | #10151E | #F3F6FB | Background | page, headers |
| surface1 | #1A212D | #FFFFFF | Surface | card, deck, attachment, field of a form |
| surface2 | #252E3D | #E4EAF3 | Surface2 | inline code, chip in Compose, offline bar, comment, Stop's disc |
| surface3 | #354054 | #D7DFEB | Surface3 | progress track |
| button2 | #2E3848 | #E4EAF3 | Raised | secondary button |
| code | #141A25 | #F8FAFD | CodeFill | diff page, code block |
| command | #141A25 | #F3F6FB | CommandFill | command box in a card |
| chip | #354054 | #FFFFFF | ChipFill | selected filter |
| tab | #354054 | #DCE5F3 | TabFill | selected tab |
| bar | #252E3D 72% | #FFFFFF 72% | BarFill | the tint of glass where the system has no Liquid Glass |
| sheet | #1A212D 86% | #FFFFFF 86% | SheetFill | the tint of a sheet's glass |
| hairline | #242C3A | #E1E7F0 | Line | separators |
| hairlineStrong | #465165 | #C0CAD9 | Border | field and bar border, grabber |
| text | #F5F8FC | #0F1620 | Text | names, questions, commands, agent text |
| muted | #B8C3D3 | #465266 | Muted | work after a name, project, section, inactive tab |
| faint | #94A1B5 | #5B677C | Faint | time, read preview, placeholder |
| disabled | #647085 | #98A4B6 | Disabled | label of a disabled control that does not fade |
| ink | #2F6DEB | #2F6DEB | AccentFill | primary fill, compose key |
| onInk | #FFFFFF | #FFFFFF | OnAccent | label on ink |
| inkPressed | #2459C6 | #2459C6 | theme only | primary while pressed |
| link | #82B4FF | #1F5FDB | AccentText | text action, caret, check mark |
| mine | #2F6DEB | #2F6DEB | Mine | own bubble |
| onMine | #FFFFFF | #FFFFFF | OnMine | text in it |
| waiting | #FF9248 | #B54400 | Waiting | orange text |
| waitingFill | #FF7A29 | #EA5A00 | WaitingFill | dot, count, usage bar over 80% |
| failed | #FF758B | #C4243F | Danger | failed, Stop, delete |
| ok | #45D69A | #08754A | Up | running, passed, done |
| unread | #6CBBFF | #0B69B7 | Unread | new result's dot and time, keyboard focus |

| Diff and code | Dark | Light | Accessor |
|---|---|---|---|
| added | #12342A, text #74E3B2 | #DFF5EA, text #08754A | AddFill, AddText |
| removed | #3E1F2A, text #FF9DAE | #FCE6EA, text #C4243F | DelFill, DelText |
| keyword | #C9A4FF | #7A3FC4 | Keyword |
| string | #9FDCA0 | #2A7A3C | Literal |
| comment | #8493A8 | #66738A | Comment |
| function | #82B9FF | #1A5FB4 | Function |

Tiles are filled with `theme.IdentityFill` of the project, #4A4F57 without one; the mark is white. In a list of whom to write to, a provider stands for itself: Claude #C96A4A, others #4A4F57.

Text on ground and surface1 has a contrast of at least 5:1, the primary label 4.6:1. White on a tile is 4.3 to 4.8, for a mark or a letter only. In light, waiting and unread text never lie on surface2.

## Type

System font (SF, Roboto, PingFang SC, Hiragino Sans), letter spacing 0 so Chinese and Japanese are never tightened. Mono is SF Mono or Roboto Mono. Nothing is smaller than 12. Text follows the system's text size; only the tab label and counts are capped, at 1.3x.

| Style | Size/line | Weight | Used for |
|---|---|---|---|
| TypeTitle | 28/34 | 700 | title of a tab |
| TypePerson | 24/30 | 700 | name on a contact page |
| TypeNavTitle | 17/21 | 600 | title of a pushed page |
| TypeName | 17/24 | 600 | name in a row and in the deck |
| TypeWork | 15/24 | 400 muted | work after a name |
| TypeReading | 16/25 | 400 | agent text |
| TypeBubble | 16/23 | 400 | own message |
| TypeComposer | 17/25 | 400 | open composer |
| TypeCompose | 18/28 | 400 | new conversation |
| TypeLabel | 16/22 | 400 | row of a card, a sheet, Settings |
| TypeTask | 16/23 | 400 | question, task in full |
| TypeBody | 15/22 | 400 | preview, second line |
| TypeButton | 16/22 | 600 | button, text action |
| TypeKind | 14/19 | 500 | what a request asks |
| TypeSection | 14/20 | 600 muted | section header, card title |
| TypeScope | 14/18 | 400 | computer name in a header |
| TypeMeta | 13/18 | 400 faint, tabular digits | time, second line of a header, counts |
| TypeTab | 12/15 | 500, selected 600 | tab label |
| TypeMonoBox | 13.5/21 | mono | command box |
| TypeMonoName | 14/20 | mono | file name, inline code |
| TypeMono | 13/21 | mono | diff, output |
| TypeMonoLine | 12/21 | mono | line number |

## Space and shape

- Page inset 16; deck and offline bar 12. A list is at most 640 wide, centred.
- Row: avatar 50, gap 12, text edge and hairline from 78. A row with an icon in a card: icon 21, label edge 50.
- Card padding 14, 10 to 12 between cards, 8 between buttons. Conversation: 19 between turns, 8 between paragraphs.
- Corners are continuous (`phone.Rounded`): command box 10; button and code block 12; card 16; deck and decision 18; glass card 22; bubble 20 with 6 at the bottom right; sheet 34 at the top; field 23; open composer 26; tab bar and compose key 30; filter 17; tile 28% of its size.
- Elevation is a change of surface, or glass for what floats. The one shadow is under the drawn tab bar and its compose key: 0 6 20 black 18%.
- A target is at least 44x44. Where the drawing is smaller, enlarge the view itself: a hit slop ends at its parent.

## Glass

What floats over a page is on glass: the bars, the keys in them, the composer, the buttons over a transcript, a sheet. What a page lists (rows, cards, bubbles, decisions) is on an opaque surface, and glass never lies on glass. The compose key beside the tabs is opaque too, as glass in the light look washes its blue out. The cards of Hosts and of a computer's page are the one exception: they are glass, as they only tell something and approve nothing.

- `phone.GlassStyle` is the material, `phone.Glass` a capsule of it around the keys of a header, `phone.SheetStyle` a sheet's, `phone.GlassPanel` and `phone.GlassRows` the cards of a computer's page. A page never sets a glass effect or a blur itself.
- **From iOS 26** it is Liquid Glass and the bars are the system's (`phone.SystemBars`): the headers put their parts into the navigation bar, and the tabs are a `UITabBar`. The system brings the rim, the shadow and the way content blurs under a bar.
- **Before iOS 26, on Android and in the browser** the same parts are drawn: a blur of 18 under the bar's tint, with an edge of the text's colour at 16% (`Colors.GlassSurface`).
- **Increase Contrast** gets the opaque surface with a border. Reduce Transparency is the system's to answer.
- A list right under a header goes through `phone.UnderBar`, so that it scrolls on under the system's bar. Where filters or the offline bar stand between, it starts below them.

## Components

**Portrait** (`FaceAvatar`). One of six embedded portraits by `Look % 6`, cropped to its centre 78%, in a circle. **Tile** (`TileAvatar`): the project's colour, the provider's mark at 52%. Sizes: 28 queue, 32 owner, 38 conversation header, 44 deck, 46 team and recipient, 50 row, 58 strip, 96 contact page. `RowAvatar` picks the right one for a row of the Activity list.

**Status dot.** Bottom right, 14, ringed by 3 of the colour behind the avatar. Waiting orange, running green, failed rose (17, with an x). Idle and done have none. The accessibility label says the status in words (`Badge.Words`).

**Tab header** (`TabHeader`), 56. Title, the computer (7 dot, name up to 96 wide, chevron 15; the dot turns faint while it does not answer), the page's own icons (44 each, in the text's colour), the owner's portrait, which opens Settings. The icons and the portrait share one glass capsule. The title stays whole and the computer's name is cut first. The offline bar stands under it. The search icon opens a field in the filters' place, on every tab.

**Pushed header** (`PushHeader`), 56. Back chevron in a 44 target with the orange count of other conversations that wait (hidden at 0); an optional avatar 38; title and faint second line, one target when they open something, with a chevron down at the second line when it chooses what the page shows; trailing actions. The way back and the actions are each a glass capsule. A hairline below a drawn header only over a scrolling conversation. In the system's bar the way back stays our own key, as it also closes what the page has open in its own place.

**Tab bar** (`TabBar`). Floats, 16 from the sides: a capsule 60 high with Team `users-round`, Activity `activity`, Workspaces `folder-open` and Hosts `server`, icon 22 over the label, the selected one filled; 10 beside it a 60 ink circle with `square-pen`. A 9 orange dot marks a tab where something waits while another shows. Hidden on pushed pages and with the keyboard up. It stands 26 above the edge on iOS and 14 above the navigation bar on Android; lists end `TabClearance` above the edge and fade into the ground under it. Tapping Activity again scrolls to the top. From iOS 26 the capsule is the system's tab bar, 83 high with its distance to the edge, whose badge in waitingFill counts what waits on a tab that does not show, and nothing fades.

**Filters** (`Chips`). 44 line, chips 34, horizontal scroll. Only filters with rows show, with their count, orange for what waits. A chip filters the list in place.

**Conversation row** (`ThreadRow`), 69. Line 1: name and work, time at the right. An agent's name is its task. Line 2, one line: for an agent the project in muted 500, then
- unread: the result's first sentence in text colour, blue time and a blue dot;
- running: what it does now, green; the text changes, the order does not;
- failed: the reason in rose and one text action, whose target is the right 96 of the row at full height;
- waiting without a card: what it asks, orange;
- queued: a clock and "queued";
- read: faint.
Swiping left shows two actions (Done and Snooze; Stop and Snooze while running). Holding opens the menu. No swipe answers a request.

**Decision card** (`RequestCard`), one component in three places. Deck: who asks and what they work on, what it asks in orange, up to 4 lines of the command, Deny and Allow once. Conversation: the whole request, opened from 12 lines on, then "Always allow" as a text row that asks for confirmation. Dock, at the foot of a tool: as the deck, without the head.
- A command breaks at spaces only. Longer than the deck shows, Allow becomes View all, which opens the conversation at the request.
- A question's options are secondary buttons, side by side when two short ones fit, else stacked. Several questions or a free answer: one button Answer, which opens the conversation. There a field under the options takes an answer of one's own, unless the agent takes its options only, and each open question of a form has its own field.
- Plan: View, Approve. Finished mission: View, Accept.
- The answer's outcome takes the buttons' place for 700ms, then the next card comes and ignores taps for 400ms. When the host refuses, the buttons return with a toast. Everything is disabled while the computer is away.
- Two or more in the deck: the next two avatars and a chevron at the right go to the next one, as swiping left does. Oldest first.
- In a conversation, after its last answer, "Next: {name}" stands in the card's place for 4s when something else waits.

**Failure card** (`FailedCard`). The reason in full and the action that goes on with the work.

**Buttons** (`Button`). 46 high; Primary ink, Secondary button2, Plain without a fill; what stops or removes is a rose text action (`DangerAction`). Pressed inkPressed or 70%, disabled 40%, busy a spinner 18 in the label's place. One Primary on a page. `Equal` shares a row between two.

**Card** (`Card`, `ActionRow`). Surface1, rows of 50 with a hairline from the label's edge, value muted at the right, chevron when it opens a page, check mark when it is the current choice. A choice pushes a list with a check mark or opens a sheet, never a desktop select. `CardTitle` names a card on the edge of its rows.

**Section** (`SectionHeader`). Name and count, 14/20.

**Strip** (`Strip`). Whom to write to: columns of 70 with a 58 avatar on an empty Activity page, 66 with 46 in Compose, where the chosen one has an ink ring 2.5, 5 out. Several people at once, a department or everyone, are a mark in a circle. Horizontal scroll.

**Sheet** (`Sheet`). Glass, corners 34, grabber, a title of its own instead of the system's bar, at most 90% high, one vertical scroll. The buttons that end a sheet with long content stand below the scroll (`Foot`). Without a foot the scroll runs on to the sheet's lower edge, and its last row ends clear of the home indicator.

**Switch** (`Switch`, `OrderSwitch`). The track is the accent when it is on and the text color at 18% when it is off, so it shows on a card and on glass alike; a fixed color disappears on one of them.

**Notice** (`Toasts`). In the middle, above the tab bar or the composer, and at the top while a sheet is open.

**Offline bar** (`OfflineBar`). Under the header, 52, surface2: `wifi-off`, "Disconnected 12 min ago", Reconnect with a spinner while it dials. It keeps the page's last content in place at full contrast.

**Empty** (`EmptyList`, `Unreached`). An icon, what is missing, the action that changes it. Only when there is nothing at all to list.

## Pages

The four tabs are Team, Activity, Workspaces and Hosts. Open Team on a fresh launch. Everything else is a page on the stack, a sheet, or Compose.

**Activity.** Decisions come first. A request shown on a card has no duplicate row. A tap anywhere on the card except its answers opens the conversation that asks. The default Active view shows running and needs-input conversations, matching All sessions: waiting rows without a card first, then pinned rows, then running work by last turn event. Keep the list still while the user touches or reads it. A tap opens the conversation.

- Group work by mission, bot or workspace across connected computers. A mission includes its workspaces and seats, a bot includes its home session and a parent includes its subagents.
- Filters show counts for Active, each status and All. Active counts running plus needs-input and stays selectable at 0. Needs input shows every open decision as a card. All, Done, Failed, Archived and search keep older conversations within reach. All sessions lists individual sessions across computers.
- When only archived results remain, a shortcut opens them. On an empty connected page the strip offers bots and staff to write to. With up to eight rows and nothing urgent, previews can use more lines.
- Offline: the deck folds into rows that wait, without buttons; running rows say when they were last seen; conversations open; answering, retrying, committing and starting are disabled.

**Conversation.** Header: avatar 38, name, work or project; the target opens the contact page. At the right +N −N in mono, which opens Changes, absent when clean. Text edge 16.
- A person's earlier orders are rows on top, one each, more than 3 collapse into one.
- Time, centred, only after a gap of 30 minutes.
- Yours: bubble at the right, at most 300. Pending or queued at 55% with a clock; tapping offers send now, edit, withdraw.
- What it did: one 44 row, "Read 9 files, ran 3 commands", its duration, a chevron to the steps. While running, a card with the command, the seconds and the last line of output.
- Agent text: no bubble, no name, no portrait. Holding it offers copy, select, read aloud, save as rule, fork from here, rewind to here, details; fork and rewind confirm, and all are accessibility actions too.
- Files changed: a card of 44 rows, path cut in the folder and never in the file name; more than 4 behind one row.
- Decision, then delivery: one card at the end of a finished turn that follows the work from commit to push, pull request, checks and merge, with the pull request's link. Merged, it is one row.
- A request scrolled off the screen leaves a 44 bar above the composer that goes back to it.

**Composer.** At rest: plus, field 46 with the microphone in it, Stop at the right while running. While a permission waits the field denies with a reason. Open: a surface with radius 22, 8 above the keyboard; attachments, text up to 40% of the free height, then plus, model, send mode while running, Stop and Send. Stop never leaves while a draft exists. Holding Send offers send to a new agent, stash and saved prompts.

**Steps.** Sheet, one flat list with search. Failed steps are open, with the last 12 lines of output; the full output is a page.

**Tools.** Changes, terminal, files, browser, scripts, commits, design: each a page with its own header and a request, when one waits, at its foot.

**Changes.** Scope under the title, a strip of files, the diff on the code surface with wrapped lines and folded unchanged runs. Tapping a line comments on it. The dock has one Primary, by state: send the comments, commit and push, create the pull request, merge, fix the checks. The pull request's link stays after delivery.

**Compose.** A full page, or the right one of two columns: recipients (primary bot, recent recipients, other bots and staff, Everyone last), the text, chips for project, branch, verification and options, then plus, microphone and the Primary: Start for an agent, Assign to {name} for a person, Send to all for Everyone, with Meeting beside it. The text is kept until the host has taken it. Offline, the Primary says that it sends once connected and is disabled.

**Contact.** Portrait or tile 96, name, role and place; four actions 64 high (new task, find, later, stop while running); cards for current work, tools, settings and earlier orders. A free agent's page also lists its workspace's agents.

**Team.** Two segments under the header, Bots and Projects, each a list of its own. The one chosen last stays, Bots at first. Search and the header's plus belong to the list that shows, and switching ends a search.
- Bots: the primary bot opens its conversation in one tap. Below it are three tiles 82 high (orders, groups, operations), then people and bots by department, rows of 64 with a 46 avatar. A row opens the conversation, or the contact page when there is none. Its second line says what blocks a bot: orange for items that need the owner, muted for the bot whose answer it waits for.
- Projects: a card for each, with its icon, name, folder and the counts that are not zero. Those with sessions come first.

**Project in Team.** Header: icon, name, number of sessions, and the plus that starts a task. Then the sessions of every computer that has the repository, under what they do: Running, Needs input, Blocked, Done, Failed, each with its count, and only those that have one. A row has a title of up to two lines and the time, then the computer behind a 7 dot, green while it answers and grey with "Offline" while it does not. The state is in the row only where it says more than the group. Done and Failed show five, the rest behind one action; what runs or waits is never folded. Tasks, the group and schedules follow as cards and take no room while there are none. A project with nothing at all shows Empty with New task.

**Workspaces.** Concrete overview before deep lists. The title counts workspaces across computers. At the top, a live status strip summarizes waiting, running, failed and unread tasks across projects and linked computers, and filters the list in one tap. Below it, a horizontal strip of surface1 project cards shows every project (including projects with no active tasks) with its live status summary, one-tap project filtering and a `+` action to start a new task; when tasks span multiple projects or computers, a Recent tasks surface1 card highlights the top urgent and recent concrete tasks for one-tap open. Project and linked-computer sections wrap their rows in surface1 cards with a compact live status summary in each header. Each row leads with a 36 point provider-and-project tile carrying its live status dot (or selection circle while choosing), keeps names chosen by the user, shows the task title for generated checkout names, surfaces status and diff counts, and opens its conversation in one tap. A separate Sessions button with a touch target of at least 44 points opens the workspace’s conversations and files, hidden during selection. More opens Board, Compare and Archived and contains grouping and filter controls; each secondary page has a back button.

**Hosts.** Check computers, connections and load here. A computer is a glass card (`LoadCard`): a dot with the name, the status in words and how it is reached, then three meters of equal width for CPU, memory and the fullest disk (with a small colored dot beside any high reading), then its sessions and any plain-language availability note. When a host is under high load, one quiet status line with a small dot sits inside its glass card with a direct close button (which dismisses and stays dismissed) and an options sheet with clear, plain-language actions—no banner over the list and no scheduler jargon. Its page has the status with the one Primary, any heavy tasks when under load, the last minute as three rows of number and line, the disks, the counts, and automatic tasks last. The computer picker in a tab header changes the active computer.

**Task board.** Pushed from Activity by the icon at the end of its filters, which shows while the computer has a board. The five columns are the filters under the header, each with its count, orange where a task needs somebody; an empty one stays. A row has the title, then in words why it failed (rose), is blocked or needs input (orange), then its computer, provider and links. A row and the plus open one sheet for reading, moving and editing, with Save as its Primary. Accept without evidence stays in the sheet and says what is missing.

**Settings.** Pushed. The computers with the current one checked, usage as bars 6 high with percent and reset time (orange over 80%), then the computer's sections, then the app's.

## Navigation

- Pages push on the platform's stack: slide, edge swipe and Android's back all pop it. Compose, the computers and other sheets lie over the stack.
- Back closes, in order: menu or dialog, keyboard, sheet, what the page has open in its own place (`phone.InPage`), the page, then from another tab to Team. In Team the system handles Back.
- A page brings its own insets: `phone.TabPage` for a tab, `phone.ListPage` for a pushed page that ends in a list, which runs on under the home indicator, `phone.PushPage` for one with something at its foot, neither for a page that draws under the keyboard itself.
- A conversation runs on under its composer to the screen's edge, and ends clear of it.

## Motion and touch

- Deck: an answered card fades into its outcome in 120ms, holds it 700ms, and the next slides in from the right in 240ms, ease-out.
- The list reorders with a spring, never while scrolled or touched. A new message rises 8 and fades in, 160ms. A working spinner turns once in 1.6s.
- Pushes are the platform's; sheets take 280ms in and 200ms out; the composer opens in 200ms and follows the keyboard.
- Reduce Motion: cross-fades only.
- Haptics: success on allow, accept and merge; light on deny, send and an option; warning when the host refuses; selection on a tab and a filter.

## Narrow and large

320 wide: nothing is removed. Names keep their width before work and project, filters and chips scroll, two buttons share a row by the length of their labels, the primary button grows to fit its label. Tablets and landscape: lists stay 640 wide in the middle, the tab bar too. From 670 × 540 the tabs stand on the left and the pages on the right, whatever device the window is on. Until a page is opened the right side lists every session under a header with `square-pen`. A new conversation opens on the right and a press in the list leaves it, with its text kept. A sheet is a card 560 wide, 24 above the lower edge and round at every corner. Pages that the desktop shares keep the phone's tabs, rows and keys.
