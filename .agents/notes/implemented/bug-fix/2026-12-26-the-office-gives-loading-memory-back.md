# Agent Note: The 3D office gives back the memory of its loading

Status: implemented

## Problem

Kaji took about 10 GB on a Mac within 15 seconds of its start, 6 GB of it Go memory. 1.4 GB of that was in use. The rest was garbage of the loading: a copy of every texture and mip level that NSGo keeps until the GPU has it, and decoded pictures. Go collects again only when the heap has doubled, so at a live heap of 4 GB during the loading the next collection waited for 8 GB. The garbage stayed for a minute or longer, and on a computer with 8 or 16 GB it pushed other apps into swap.

The desktop browser has a second constraint. Its wasm32 address space holds at most 4 GiB. Loading the plaza reached 3,975,380,992 bytes in use and failed to allocate another 512 KiB before the first frame could finish.

## Decision

`stage` in `apps/kaji/internal/ui/studio/world.go` remembers the device of a scene it has just set up. After that scene's first frame it waits, off the UI goroutine, until the GPU has finished the frame and calls `debug.FreeOSMemory`. This happens once for each scene that is loaded: at the start, for another floor or company, and after a lost device.

A new device's scene is loaded by its first frame rather than as soon as the device is there. Nothing is drawn behind a locked screen or in a window that has not been shown yet, so there the office used to be loaded, held 3.3 GB and gave none of it back until somebody looked.

Without the wait the call came too early. The copies were still queued for the GPU and nothing was returned.

In the desktop Web entry point, `apps/kaji/main.go` caps the Go soft memory limit at 2800 MiB before startup. A lower limit supplied by the host stays in force. This gives the collector time to reclaim temporary allocations during loading and leaves room for the program, its embedded assets and the rest of the runtime. The phone has a separate entry point.

## Alternatives considered

- On native platforms a fixed memory limit applies to the whole life of the app and can cause continuous collection when the live heap exceeds the limit. The desktop browser has a fixed address space even on a machine with ample RAM.
- A timer after the loading: how long the GPU takes differs by a factor of ten between computers.

## Consequences

- 3.2 GB of graphics memory, which are the textures. The models hold 506 million pixels, 356 million of them in 20 pieces of furniture with one picture of 3072 and two of 2048 pixels each. A later `kaji-assets/runtime` brings that furniture down to one picture of 1536 and two of 1024 pixels, 89 million in all, which takes the graphics memory to 2.5 GB. The characters stayed at 4096 pixels here; [a later note](2026-12-27-smaller-scene-pictures.md) makes them smaller.
- 620 MB of decoded pictures, which the scene's assets keep so that another floor opens without decoding them again.
- Native peak usage stays the same. Web startup spends more time collecting. Recheck the budget when scene assets grow or the live heap approaches the limit.

## Verification

Measured in a macOS window on Apple silicon with `footprint` and `runtime.MemStats`, 40 seconds after the start: 10 GB before, 6.1 GB after; Go memory 5978 MB before, 2043 MB after. With the smaller furniture textures the footprint is 5.3 GB, and each piece rendered alone at 720 pixels looks the same. There is no automatic test, because the headless tests have no GPU.

Build the desktop app with `go tool nsgo build -target web apps/kaji` and serve its output in Chrome. At 1280 × 800 the original build ran out of memory in about 27 seconds. With the limit in place the plaza rendered, kept the desktop controls at 420 pixels wide and opened the map after the window returned to 1280 pixels. A separate run with GC tracing and the same budget showed 1258 MiB of live heap after the first frame.
