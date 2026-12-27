# Agent Note: Loading the 3D scene takes less memory and gives it back

Status: implemented

## Problem

After [the pictures became smaller](2026-12-27-smaller-scene-pictures.md) the app still went through a peak of 3.7 GB while the campus loaded and 5.2 GB for the office, and much of it stayed. There were three causes:

- The models' pictures were decoded all at once while the scene was built, and stayed decoded for the life of the app.
- Go collects its garbage when the memory in use has doubled. With 500 MB to 1 GB in use, that leaves as much garbage again at the moment the graphics card takes its own copy.
- On macOS a page that was in use while the process started another process stays with the app after Go has freed it, until it is written again. A program that takes 500 MB, starts `/usr/bin/true`, frees the 500 MB and calls `debug.FreeOSMemory` keeps a footprint of 507 MB; without the other process it is 8 MB. The likely reason is that Go starts processes with a fork, which makes the pages copy-on-write, and that `madvise(MADV_FREE_REUSABLE)` then does nothing. Kaji starts processes at any time, also while the scene loads. `debug.FreeOSMemory` then reports the memory as returned, and the footprint does not move.

## Decision

- The scene's assets use `scenemodel.Assets.KeepImagesPacked`: the pictures stay as JPEG or PNG, and at most three are decoded at a time, each for its upload.
- `loadLean` lets Go collect after 30 percent of growth instead of 100, from the start of `prepareFrom` to the end of the first frame.
- `giveMemoryBack` replaces the call of `debug.FreeOSMemory` after the first frame. On macOS it also writes the free pages once and frees them again.

## Alternatives considered

- A memory limit (`debug.SetMemoryLimit`): a limit below what the scene needs makes Go collect without pause, and what it needs differs by floor and staff.
- Starting processes with `posix_spawn`, which copies nothing: Go's `os/exec` cannot do it on macOS, and Kaji and its libraries start processes in many places.
- Tight collection for the whole life of the app: it costs CPU time all the time for a peak that only the loading has.

## Consequences

- Opening another floor decodes the pictures again.
- Writing the free pages takes 0.1 to 0.4 seconds off the UI goroutine, once for each scene.
- The write queue of NSGo still holds all textures until the first frame is submitted, which is the largest part of the remaining peak. That is repaired in NSGo.

## Verification

TABLE
