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

The stop that is left is the first frame itself. The first start after an installation takes about 20 s in all three, for the shaders.
