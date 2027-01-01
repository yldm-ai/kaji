# Skyport

Skyport is a 3D campus where the agents that work for you have characters. It is the world of Kaji Studio, an app of its own for macOS that has the console of the desktop app inside. The Studio button in Kaji downloads and opens it.

## Play on the computer

![Mira, Ken and Luna at the Star Gate plaza with the waterfront Ferris wheel in the distance](images/skyport/gate-2e8ed58310fc.webp)

*The Skyport screenshots show the development branch. The plaza and waterfront include changes made after v0.1.0.*

The waterfront promenade connects seven districts. From the Star Gate plaza, walk west to the Archive or east to the Guild garden. Open the star chart with **M** to jump directly to a district.

Start at the Star Gate and talk to Mira. Choose **Use the festival demo** for a short rehearsal, or choose a base at the Archive, recruit a captain in the Guild garden and meet Ken at the Atelier. Pick a crew size, write a brief and select **Seal the commission** to send it to the host. The Observatory receives the report. Accept the milestone to earn XP and unlock festival lights at the Clock tower.

| Control | Action |
| --- | --- |
| WASD or click the ground | Walk |
| Shift while moving, Space | Sprint, jump |
| Q and E | Turn the camera |
| F or click a character | Approach and talk |
| M or click the compass | Open the star chart and travel |
| Click the tracked objective | Travel to the next guide or approach them |

Find a golden star in each of seven districts. Walk up to each star to collect it and hatch Pip, a flying companion. Meet the guides and enter the Product studio to earn the Skyport explorer title. Stars and visits stay on this device. Accepted commissions and XP belong to the selected host.

| [Star chart](images/skyport/atlas-676cd684be5e.webp) | [Guild garden](images/skyport/guild-608b449d7308.webp) | [City waterfront](images/skyport/waterfront.webp) |
| --- | --- | --- |
| ![Choose City, Beach or a Skyport destination](images/skyport/atlas-676cd684be5e.webp) | ![Meet Luna under the cherry trees in the Guild garden](images/skyport/guild-608b449d7308.webp) | ![Explore the street and its six tram stops](images/skyport/waterfront.webp) |

Open the backpack to browse eight destinations, eight Atelier tools and every section of the settings. Pin up to three items for quick access on this device. A shortcut opens the current host’s tools. Choose the guide at the bottom of the backpack to resume the tracked quest.

In the plaza, open the letter to write a dispatch. Pick a bookshelf in the Archive to edit a project, or choose a party member in the Guild garden to open their workspace. The Clock tower dial creates a schedule. At the Signal house, choose a star to open a section or reveal its destinations. Pinned settings open directly.

![The console inside Skyport with a pull request open for review, the composer below and the files on the right](images/skyport/review-fd9f132660da.webp)

At the Atelier, choose a tool from the belt below the scene. The buttons above it open tasks, files, document controls and a message to the active session. The browser opens on a compass. Enter an address or pick a running service to load a page.

The hammer opens the current district’s tools. Choose **Return to the map** to resume exploration. Talk to Aya at the Signal house to start in the tools on the next launch. New installations follow the system's light or dark look. Existing appearance preferences still apply.

## Lead a product through three rooms

1. Start with **Demo** to rehearse a product launch. Enter a goal such as “Design a one-screen calendar for shift workers” in Product. Set a hiring limit of one to three and commission the team.
2. The lead chooses roles and assignments. Each hire gets a separate child session. Workers take turns in the same workspace and pass reports to the next person. Open a conversation to answer permission prompts or give feedback. The lead reviews the reports before asking for your decision.
3. Inspect the changes, request revisions with another brief or accept the milestone for XP. Move to Engineering to build, then Launch to check the result. Accept a milestone in each room for a trophy. Acceptance records your decision without merging or publishing.
4. Select a milestone to revisit the team. New commissions on that product use its latest handoff. Choose **New product** to start a separate workspace.

Demo simulates reports and makes no product edits. For actual work, open the lead menu and select an existing Bot or hire a lead with your configured provider. Real turns can incur charges. Employees inherit the lead’s model and permission mode. New leads have the default mode of their agent, which is full access unless you set another one. The practice folder is a fresh local directory, Git projects get a separate worktree, and ordinary folders are edited directly. Even a demo commission creates workspace and conversation records.

The desktop scene uses [NSGo Game](https://github.com/nsgo-dev/nsgo-game) with a perspective camera, a fixed-step game loop and original Kiln models. The application embeds the finished models and illustrations. The phone uses neither: it shows plain icons and never starts the game loop. Software rendering uses a projected navigation chart with the same movement and interactions.

## Artwork

Kaji pins `github.com/yldm-ai/kaji-assets/runtime` in `apps/go.mod`. A normal Go build downloads the prebuilt assets and embeds them in the binary. Running Kaji needs no asset checkout or network connection for Studio artwork.

To edit Studio assets locally, clone [kaji-assets](https://github.com/yldm-ai/kaji-assets) into `./kaji-assets` and run `go work use ./kaji-assets/runtime` at the Kaji root. Keep the change local. Run `go work edit -dropuse=./kaji-assets/runtime` to return to the published version.

Run `python3 apps/studio/internal/studio/models/rebuild.py --sources-only` to verify source inputs. Omit the flag to rebuild the pinned source revision with Blender, Kiln and a POSIX shell and compare it with that revision’s prebuilt runtime. To refresh an editable checkout, run `KAJI_ASSETS=./kaji-assets python3 apps/studio/internal/studio/models/rebuild.py --write`. The partial builder under `apps/studio/internal/studio/models/` also requires `KAJI_ASSETS` for writes. Update the module version and the source revision in `apps/studio/internal/studio/models/rebuild.py` together when adopting a new release.
