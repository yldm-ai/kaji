# Agent Note: "Go" sends the address that was typed

Status: implemented

## Problem

On Linux a press beside a field takes the focus off it before the press itself is heard. The address bar goes back to the page's address once the person leaves it, so a press on "Go" opened the old page again. The mouse was spared, because resting on the bar counts as being there, but a finger hovers nowhere.

## Decision

The bar remembers what the person had typed when it goes back to the page's address, and "Go" sends that when its press ends within two seconds. A page that loads, another tab or Escape forgets it.

## Alternatives considered

- **`NoFocus` on the button**: Linux then leaves the focus in the field during the press, but the button is no longer a stop for Tab.
- **Wait before going back**: the old address would stay away for a moment each time the field is left, and a slow press would still lose the text.

## Consequences

- The field shows the page's address for the moment between the two.
- Somebody who leaves the field and presses "Go" within two seconds goes to what they typed.

## Verification

`TestThePageLeavesATypedAddressAlone` leaves the field without a mouse and then presses the button.
