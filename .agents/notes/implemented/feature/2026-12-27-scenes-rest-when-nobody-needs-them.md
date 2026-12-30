# Agent Note: Scenes rest when nobody needs them

Status: implemented

## Problem

The portrait beside every page is the campus itself, drawn in 3D. It drew at least 30 frames a second for as long as the window was open, and at the full rate of the display while anything else in the window moved, such as the spinner of a working agent. On an idle Mac this took most of a processor core. The city also drew a street that stood still, and every scene kept its rate with nobody at the computer.

## Decision

- The portrait moves for two seconds after a page opens or after its people change, then its loop goes idle and the last frame stays. Agents at work make the floor anew all the time, so only a change of what the portrait shows counts.
- A GPU view draws a frame only if the loop has made a step since the last one, or if its drawable is new. Its rate is then that of the loop, whatever the display does.
- The city draws only if its clock, the camera or its size changed. It stands still under the tram map and with reduced motion.
- After a minute without input in any app the campus, the office, the city, the beach and the canvas of a swarm make 10 steps a second, and so draw 10 frames. A step covers the time since the last one, so people walk as fast as before. The step rate itself has to fall: `Loop.DrawRate` only caps `Loop.Draw`, which these scenes do not use, and otherwise asks the display to slow down. The display does so alone in a still window, but keeps its full rate while anything else in the window moves, and the scenes then went on with 30 frames a second.
- The office finishes opening even if the computer was already idle at launch. The first frame and the fade need the same clock as the people in the room. Once the picture is gone the office can stop immediately.
- After five minutes the campus, the office, the city and the beach stand still and draw nothing until the next input. The canvas goes on, since a person may follow a swarm from across the room, and it rests by itself once the painters are done.
- Input in the window can reach a scene while the system still reports that the computer is idle. A key, a pointer or a movement command wakes the scene for 15 seconds from the last interaction. This lets the player walk to the lift and board it. Background changes to the crew do not keep the clock running.
- A frame itself costs less since nsgo-game `bb4ad00d6` (its #5205): the renderer measured every vertex of every still part several times in each frame, and now keeps the boxes. A still scene of 100 objects with 10,000 vertices each is prepared in 0.14 ms instead of 9.2 ms on an Apple M4 Pro.

## Alternatives considered

- **`ViewProps.OnDemand` with a wake for each step**: a wake from outside the frame draws one frame later, and the names over people would then swim while the camera turns.
- **Take the portrait away while a page is open**: each return to the campus would build the scene and its textures again.
- **`Loop.DrawRate` alone while nobody is there**: it was the first version, and it did not hold beside a spinner.

## Consequences

The portrait is a picture most of the time. A window that is covered, minimised or hidden already stopped all of this, as did a display that sleeps.

## Verification

`TestPortraitComesToRest` counts the frames on a display at 120 Hz: at most 150 in the first ten seconds and none in the minute after, where the view drew 1200 and 7200 before. `TestScenesRestWhileAway` counts the steps on a display that another loop keeps at 120 Hz: 30 a second, 10 after a minute, none after five, 30 again. `TestKajiIdleScreens` checks 30 frames a second in the office, 10 with nobody at the computer, and a still room after five minutes. With the computer still idle it presses V, checks the camera change, waits for the room to stop again and checks that returning to the computer restores 30 frames a second.

`TestOfficeOpensWhileAway` keeps the opening picture up past five minutes without input, checks that the clock stops as soon as the picture goes away, then checks that input starts it again.
