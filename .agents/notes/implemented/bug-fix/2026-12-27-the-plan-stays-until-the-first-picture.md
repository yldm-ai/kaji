# Agent Note: The plan stays until the first picture of the 3D scene

Status: implemented

## Problem

After an installation the campus showed an empty page for many seconds. The first frame needs all shaders, and macOS compiles them only when the graphics card gets that frame. Kaji had taken the plan of the floor away before, as soon as the scene was handed over. It is easy to miss on a developer's machine: macOS keeps compiled shaders for each bundle identifier, and programs without one, such as tests, share a folder.

Measured with a test program in a bundle of its own with an empty shader cache, on an Apple silicon Mac at a load of 55: the first frame was drawn after 2.4 s and on screen after 17.5 s. At the second start the picture followed 0.8 s after the drawing.

## Decision

- The plan of the floor, or the opening of the office, stays until the graphics card has finished the first frame of the scene.
- When the first picture takes longer than two seconds, a line over the plan says that the 3D view is being prepared.
- Another floor of the same building shows its plan while it loads. Before, the view was empty.

## Alternatives considered

- Compiling the shaders at another time, or several at once: that shortens the wait, which is work in NSGo, but there is always a first time.
- The line from the start: a normal start takes less than two seconds, and a line that flashes up says nothing.

## Consequences

- The wait after an installation is as long as before.
- On a busy computer the line can also show at later starts.

## Verification

`TestPreparingSaysWhatTheUserWaitsFor` checks the line. Tests draw without a graphics card and get the plan for good, so the change from the plan to the scene has no automatic test.
