# Agent Note: Loading the 3D scene takes less memory and gives it back

Status: implemented

## Problem

After [the pictures became smaller](2026-12-27-smaller-scene-pictures.md) the app still went through a peak of 3.7 GB while the campus loaded and 5.2 GB for the office, and much of it stayed. There were two causes:

- The models' pictures were decoded all at once while the scene was built, and stayed decoded for the life of the app.
- Go collects its garbage when the memory in use has doubled. With 500 MB to 1 GB in use, that leaves as much garbage again at the moment the graphics card takes its own copy.

## Decision

- The scene's assets use `scenemodel.Assets.KeepImagesPacked`: the pictures stay as JPEG or PNG, and at most three are decoded at a time, each for its upload.
- `loadLean` lets Go collect after 30 percent of growth instead of 100, from the start of `prepareFrom` to the end of the first frame.

## Alternatives considered

- A memory limit (`debug.SetMemoryLimit`): a limit below what the scene needs makes Go collect without pause, and what it needs differs by floor and staff.
- Writing the free memory of Go once after the loading, and then freeing it again. macOS counts a page that was in use while the process started another one as in use until it is written again, although Go has freed it: a small program that takes 500 MB, starts `/usr/bin/true` and frees the 500 MB keeps a footprint of 507 MB, against 8 MB without the other process. Go starts processes with a fork, which makes the pages copy-on-write. In the scene, with processes started during the loading, writing the pages brought 91 MB for the campus and 58 MB for the office, took 0.3 seconds instead of 0.06 to 0.09, and is code that nobody would expect. Not worth it.
- Tight collection for the whole life of the app: it costs CPU time all the time for a peak that only the loading has.

## Consequences

- Opening another floor decodes the pictures again.
- The write queue of NSGo still holds all textures until the first frame is submitted, which is the largest part of the remaining peak. That is repaired in NSGo.

## Verification

TABLE
