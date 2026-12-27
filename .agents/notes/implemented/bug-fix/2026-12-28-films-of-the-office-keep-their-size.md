# Agent Note: The films of the office keep their size

Status: implemented

## Problem

To save memory, the films on the screens of the 3D office had been drawn with fewer pixels and half as many frames: the short films with 160 by 90 instead of 224 by 126 pixels, the flight film with 192 by 108 instead of 320 by 180, and all with 60 instead of 120 frames. The picture of the report screens had been halved too. Compared at normal size, three things were worse:

- The films show coarser blocks, and small words such as "START" cannot be read.
- The player shows 60 frames a second whatever the length of the film, so half the frames made each film run twice as fast: one second instead of two.
- The labels are drawn with a bitmap font that scales by whole numbers only. In the halved report picture the heading needed a scale of 1.5, got 2 and no longer fit, so its end was cut off. The longest one, "PLAYER SUPPORT AND DEVICE LAB", did not fit before that either.

## Decision

The films and the report picture have their former sizes and 120 frames again. A heading that does not fit with the large letters gets the next smaller ones. The status screens stay at half size and the people of the office keep their lighter models, because no difference can be seen there at normal size.

`TestFilmsKeepTheirPace` checks that a film lasts two seconds, and `TestReportHeadingsFit` that every heading ends inside its picture.

## Alternatives considered

- Full size with 60 frames shown at 30 a second: about half of the memory of the films. It would be a new look with less smooth motion and was not compared, so it stays open for later.
- Everything back to the former sizes: about 200 MB more at rest and 600 MB more while loading for models whose difference shows only in single pixels at the hair.
- Smaller films with a larger font: the pictures would have to be composed again, and the blocks remain.

## Consequences

- The office takes about 90 to 110 MB more at rest and 300 to 360 MB more while it loads than with the small films. Before the memory work it took about 1400 MB at rest and 4000 MB while loading.

## Verification

Measured on an Apple silicon Mac at 3024 by 1898 pixels without a window, the median of three starts each:

| | Graphics of the scene | At rest | Peak |
| --- | --- | --- | --- |
| First floor, small films | 722 MB | 1037 MB | 2870 MB |
| First floor, now | 812 MB | 1128 MB | 3175 MB |
| Second floor, small films | 704 MB | 1012 MB | 2788 MB |
| Second floor, now | 798 MB | 1122 MB | 3145 MB |

Pictures of 51 views of both floors, before and after, differ only where a film or a report screen is in view.
