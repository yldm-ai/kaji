# Agent Note: The shadows of the office take a quarter of the memory

Status: implemented

## Problem

The sun of the office drew its shadows into maps of 4096 by 4096 pixels. They were 134 MB of the textures on the GPU and are drawn again in every frame.

## Decision

The maps have 2048 by 2048 pixels, which is 100 MB less.

## Alternatives considered

- 3072 pixels: shadow maps have to be a power of two.
- 1024 pixels: not compared, as the thin desk legs and monitor stands are the reason for the size.

## Consequences

- Text and models are not touched, only the edges of shadows.

## Verification

The product room was drawn at 3024 by 1898 with both sizes at the nearest, the normal and the farthest zoom and in first person. A second drawing with 4096 was the same in every pixel. Of the 5.7 million pixels, those that differ by more than 5 percent of a color between 4096 and 2048 are:

| View | Pixels |
| --- | --- |
| Nearest zoom | 2291 |
| Normal zoom | 932 |
| Farthest zoom | 0 |
| First person | 3 |

Side by side the pictures look the same at the nearest and the normal zoom, where the differences lie along the edges of shadows.
