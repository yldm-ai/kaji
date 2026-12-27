# Agent Note: Each stage of the 3D scene loads only its own models

Status: implemented

## Problem

The campus and the office are two stages built from the same scene file. Each of them loaded every model of the file and hid what belongs to the other one. A hidden model takes as much memory as a visible one: of the 452 MB of textures the campus had on the GPU, about 190 MB were furniture and staff of the office.

## Decision

`keepStage` removes the models of the other stage from the scene document before it is built. The objects stay as empty nodes, because `officeNodes`, `sceneMode` and the poses go through them by name. The staff layer is left out of the campus as a whole, as an empty pool is what that code already handles.

The star and the spirit are in the campus layer but follow the player on both stages, so they keep their models.

The campus is now also read and assembled off the UI goroutine, as the office was when it opened. The plan of the floor stays on the screen until the first frame is ready. Handing the assembled scene to the GPU still happens on the UI goroutine, because the device can be used only there: 1.7 to 2 seconds on an Apple silicon Mac under load, before and after this change.

Each stage always built a scene of its own, so going from the campus to the office loaded the office before this change too. Nothing of the other stage was ever shown: `sceneMode` hid it in every frame.

## Alternatives considered

- Compressed textures (one UASTC file, turned into BC7 on desktops and ASTC on phones when it is uploaded): a quarter of the memory, which is about 120 instead of 452 MB for the campus and about 460 instead of 727 MB for the office, or about 70 MB for the campus after this change. The download would grow by an estimated 40 MB, from 22 MB of JPEG and PNG to about 65 MB, as eight sample pictures became 2.5 to 5 times larger. Normal maps and soft gradients are expected to look worse, which was not compared, and the screens with text would have to stay as they are.
- Halving pictures that are larger than they appear: at the nearest zoom of the office only the monitors, the chair, the cooler and some posters have more than twice the detail that the screen shows. That is about 25 MB, and in first person none of them is too large.
- 1024 pixels for the heroes: 118 MB, but the close-up of a face shows it.

- Two scene files: the cast, the lights and the environment would have to be kept the same in both.
- One stage that loads the other part when the player walks through the door: a stage already lives only as long as its view, and going from one to the other builds the next one.

## Consequences

- A model that both stages show has to be in a layer other than `campus` and `office`.

## Verification

Memory of the scene on the GPU, on an Apple silicon Mac:

| Stage | Textures before | after | Buffers before | after |
| --- | --- | --- | --- | --- |
| Campus | 452 MB | 259 MB | 376 MB | 249 MB |
| Office | 695 MB | 684 MB | 584 MB | 572 MB |

Three rooms of each stage and the seven portraits of the guides were drawn before and after, and every picture is the same byte for byte.

Going between campus and office ten times each does not grow: after every leave nothing is left on the GPU, and the heap stays at 973 MB after the campus and 1000 MB after the office (1190 and 1200 MB before). What stays are the decoded models, which the next visit uses again.
