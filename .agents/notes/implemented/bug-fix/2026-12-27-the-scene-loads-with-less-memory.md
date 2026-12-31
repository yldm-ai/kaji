# Agent Note: Loading the 3D scene takes less memory and gives it back

Status: implemented

## Problem

After [the pictures became smaller](2026-12-27-smaller-scene-pictures.md) the app still went through a peak of 3.7 GB while the campus loaded and 5.2 GB for the office, and much of it stayed. There were three causes:

- The models' pictures were decoded all at once while the scene was built, and stayed decoded for the life of the app.
- Go collects its garbage when the memory in use has doubled. With 500 MB to 1 GB in use, that leaves as much garbage again at the moment the graphics card takes its own copy.
- Pictures, vertices and the files of the models stayed in memory after the graphics card had its own copy, and caches for the next scene kept them for good. That was about 1 GB.

## Decision

- The scene's assets use `scenemodel.Assets.KeepImagesPacked`: the pictures stay as JPEG or PNG, and at most three are decoded at a time, each for its upload.
- `city.LoadLean` lets Go collect after 30 percent of growth instead of 100, from the start of `prepareFrom` to the end of the first frame. The city and the campus share it: one can load while the other still does, and with a count each, the last one to end kept Go at 30 percent for good.
- `setup` calls `Built.DropUploadedData` once the renderer exists. Positions and indices stay for picking.
- The caches of the assets, of the refined meshes and of the screens are gone, as they would keep what is dropped. Each scene loads its own models, which takes 0.1 s for the campus and 0.4 to 0.9 s for the office in the background.

## Alternatives considered

- A memory limit (`debug.SetMemoryLimit`): a limit below what the scene needs makes Go collect without pause, and what it needs differs by floor and staff.
- Writing the free memory of Go once after the loading, and then freeing it again. macOS counts a page that was in use while the process started another one as in use until it is written again, although Go has freed it: a small program that takes 500 MB, starts `/usr/bin/true` and frees the 500 MB keeps a footprint of 507 MB, against 8 MB without the other process. Go starts processes with a fork, which makes the pages copy-on-write. In the scene, with processes started during the loading, writing the pages brought 91 MB for the campus and 58 MB for the office, took 0.3 seconds instead of 0.06 to 0.09, and is code that nobody would expect. Not worth it.
- Tight collection for the whole life of the app: it costs CPU time all the time for a peak that only the loading has.

## Consequences

- Opening another floor reads the models and decodes the pictures again.
- A lost device needs a new scene. That was so before.
- The write queue of NSGo still holds all textures until the first frame is submitted, which is the largest part of the remaining peak. That is repaired in NSGo.

## Verification

Footprint of a process that opens one stage at 3024 by 1898 pixels with every seat taken, on an Apple silicon Mac, three runs each. Before is main at 8274f0afc:

| | Campus, before | Campus, now | Office, before | Office, now |
| --- | --- | --- | --- | --- |
| Highest while loading | 2.24 to 2.29 GB | 1.83 to 1.85 GB | 4.56 to 4.70 GB | 3.87 to 3.96 GB |
| 9 seconds without drawing | 1.19 to 1.23 GB | 0.94 to 0.96 GB | 2.28 to 2.29 GB | 1.65 to 1.66 GB |

`TestLoadLean` checks that scenes that load at the same time leave the garbage collection as they found it.
