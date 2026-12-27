# Agent Note: The 3D scene arrives while the window goes on

Status: implemented

## Problem

Opening the campus or the office stopped the window for 1 to 2 seconds, longer on a busy Mac, although the scene was already assembled in the background. Its pictures and meshes went to the graphics card in one go, and that has to happen on the UI goroutine.

## Decision

- `setup` gives the renderer an uploader for its scene (`scenemodel.RendererOptions.SceneUploader`). `receive` brings 24 MB with each frame. The background decodes at most four times as much ahead.
- The plan of the floor stays until everything has arrived and the first frame is on the screen (see the note `2026-12-27-the-plan-stays-until-the-first-picture.md`). Nothing builds up in pieces.
- `DropUploadedData` waits until everything has arrived.

## Alternatives considered

- More per frame: 24 MB take about 5 ms to copy, which leaves a frame of 60 Hz its time. The office then arrives within about 50 frames.
- Showing what has arrived so far: furniture and people would pop up one after another.

## Consequences

- The memory at the peak is about 10 % higher until nsgo#6538 is in the app.
- The upload is spread over about 30 frames. The first picture still comes sooner than before, as nothing waits for the decoding of a picture on the UI goroutine.

## Verification

`TestZZFinal`, a measuring program that is not part of the repository, opened both scenes at 3024x1898 on a Mac Studio with an M1 Max, three times each. "Before" is main at 8274f0afc. "After" also has the memory work of #1036.

| | Before | After | After, with nsgo#6538 |
|---|---|---|---|
| Campus, longest stop of the window | 1.3-1.4 s | 0.5 s | 0.5 s, once 1.0 s |
| Office, longest stop of the window | 1.9-2.2 s | 0.5 s | 0.5 s |
| Campus, first picture | 3.3-3.5 s | 1.9-2.0 s | 1.8 s |
| Office, first picture | 5.2-6.2 s | 3.0-3.1 s | 2.7 s |
| Campus, peak | 2031-2042 MB | 1657-1682 MB | 1093-1235 MB |
| Office, peak | 4383-4466 MB | 3910-3963 MB | 2325-2340 MB |

On a MacBook with Apple silicon, the exact state of this change (four runs of each scene, the first start left out of the times of the picture) against `main` with #1036, at a similar load:

| | `main` with #1036 | This change |
|---|---|---|
| Campus, longest stop of the window | 0.74-0.83 s | 0.37-0.48 s, once 0.72 s |
| Office, longest stop of the window | 0.95-1.19 s | 0.36-0.38 s |
| Campus, first picture | 1.7-1.8 s | 1.4-2.2 s |
| Office, first picture | 2.6-3.1 s | 2.4-2.5 s |
| Campus, idle | 940-963 MB | 940-957 MB |
| Campus, peak | 1832-1851 MB | 2029-2061 MB |
| Office, idle | 1650-1663 MB | 1630-1683 MB |
| Office, peak | 3874-3958 MB | 4263-4300 MB |

The peak is about 10 % higher than before for a moment, most likely as Metal keeps the data of several uploads until the graphics card has them. nsgo#6538 lowers it far below that: 1.3-1.4 GB for the campus and 2.6-2.8 GB for the office in an earlier measurement. Half as much data for each frame, or collecting Go's garbage before the upload, did not change the peak.

The stop that is left is the first frame itself. The first start after an installation takes about 20 s in all three, for the shaders.
