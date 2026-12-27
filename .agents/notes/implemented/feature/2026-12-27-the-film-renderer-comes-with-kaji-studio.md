# Agent Note: the renderer of model films comes with Kaji Studio only

Status: implemented

## Problem

`kaji-stage` films a 3D model that Kiln built. It was in every package of Kaji, where it took 96 of 520 MB, and 53 of 206 MB of the download. The button that makes a film is in the office of Kaji Studio. In Kaji only the command `kaji kiln` asks for one.

## Decision

- Only Kaji Studio brings `kaji-stage`.
- Kaji and Kaji Studio share one daemon, and the daemon renders. It may be the one of Kaji, or a release it updated itself to, with no `kaji-stage` beside it. So Kaji Studio links its own as `kaji-stage` in the home of the daemon each time it connects to the daemon of its computer. The daemon looks beside itself, then for this link, then on `PATH`.
- Where there is none, the app and the command say that it comes with Kaji Studio.

## Alternatives considered

- **Render in Kaji Studio instead of the daemon**: a film of a model on another computer would then need the model here, and `kaji kiln` would have no renderer at all.
- **Send the path with each request**: the daemon would run a program that a client names.
- **Download it when it is first needed**: another signed file in each release for a feature few use.

## Consequences

- A computer that has only Kaji, or only the command, films nothing until Kaji Studio has run there once. That was so for the command alone already.
- The link leads nowhere when Kaji Studio is removed, and the daemon then says that the renderer is missing.
- 32 MB of `kaji-stage` are a sound font for MIDI that nsgo-stage brings with its audio package. The films use no MIDI.
