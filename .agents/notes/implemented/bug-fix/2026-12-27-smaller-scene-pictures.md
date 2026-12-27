# Agent Note: The pictures of the 3D scene are as large as the camera can show

Status: implemented

## Problem

With its window visible the app had a footprint of 3.1 GB. The GPU holds the pictures of the models unpacked, with their smaller copies, and they were the largest part of it. The seven heroes had one picture of 4096 by 4096 pixels each, which is 85 MB apiece and 600 MB together. The staff had 2048, the furniture 1536 for the color and 1024 for the surface and normal maps. All pictures of the embedded models took 1213 MB. Phones load the same files.

## Decision

`kaji-assets/runtime` ships the heroes with 2048 pixels, the staff with 1024 and the furniture and exhibits with 1024 for the color and 512 for the maps. Together they take 376 MB on the GPU. The originals stay in `kaji-assets`.

The sizes follow from what the camera can show, compared as pictures at 3024 by 1898 pixels:

- Heroes in the third-person view: no visible difference between 4096 and 2048.
- Heroes in the close-up of a face: slightly softer hair and eyes with 2048, clearly blurred with 1024.
- Staff at the nearest zoom of the office: no visible difference between 2048 and 1024.
- Furniture from 2.4 m: no visible difference.

`TestScenePicturesFitInMemory` keeps every picture at 2048 pixels or below and all of them together below 420 MB unpacked.

## Alternatives considered

- 1024 pixels for the heroes too: another 110 MB less, but the close-up shows it.
- Compressed textures (ASTC, BC7): a quarter of the memory at the same size, but every platform needs its own format in the packs.

## Consequences

- The close-up of a face is slightly softer than before.
- The packs are 11 MB smaller, and so is the app.
- The decoded pictures in Go memory and the peak of the loading shrink with the pictures, but both are still there.

## Verification

Measured on an Apple silicon Mac with a probe that loads the scene with every seat taken and draws it at 3024 by 1898 pixels on a Metal device without a window, with `footprint`:

| | Campus | Office |
| --- | --- | --- |
| Peak of the loading before | 6619 MB | 7606 MB |
| Peak after | 3693 MB | 5207 MB |
| Footprint after 40 frames before | 4685 MB | 4581 MB |
| Footprint after | 2621 MB | 3480 MB |
