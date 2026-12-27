# Agent Note: The 3D scene arrives while the window goes on

Status: implemented

## Problem

Opening the campus or the office stopped the window for 1 to 2 seconds, longer on a busy Mac, although the scene was already assembled in the background. Its pictures and meshes went to the graphics card in one go, and that has to happen on the UI goroutine.

After an installation there was a second gap. The first frame needs all shaders, and the graphics card compiles them only then, which can take a quarter of a minute. The plan of the floor was already gone at that time, so the page stayed empty.

## Decision

- `setup` gives the renderer an uploader for its scene (`scenemodel.RendererOptions.SceneUploader`). `receive` brings 24 MB with each frame. The background decodes at most four times as much ahead.
- The plan of the floor stays until the graphics card has finished the first frame with the whole scene. Nothing builds up in pieces.
- Another floor of the same building shows its plan while it loads. Before, the view was empty.
- `DropUploadedData` waits until everything has arrived.

## Alternatives considered

- More per frame: 24 MB take about 5 ms to copy, which leaves a frame of 60 Hz its time. The office then arrives within about 50 frames.
- Showing what has arrived so far: furniture and people would pop up one after another.
- Compiling the shaders while the scene is still on its way, which could shorten the first start after an installation: not tried. The plan has to stay for that time in any case.

## Consequences

- The first picture comes a little later than the scene could be drawn at the earliest, as the upload is spread over frames.

## Verification

TABLE
