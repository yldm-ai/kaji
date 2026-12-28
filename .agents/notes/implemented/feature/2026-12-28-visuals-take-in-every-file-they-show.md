# Agent Note: Visuals take in every file they show

Status: implemented

## Problem

A visual can show files of the workspace, but only those named by `<img src>` came along. A background or a font in CSS, a picture for a wider screen, the picture before a video, sound and video stayed empty, and the agent was told that everything went well.

## Decision

- The page takes in what `src`, `srcset`, `poster`, the `href` of an SVG picture, and `url()` in a `<style>` or a `style` attribute name: pictures, sounds, videos, fonts and subtitles. A lexer for CSS finds the addresses, so that text and comments that look like one stay as they are.
- Every one of them passes the same checks as a picture: a file inside the workspace after links are resolved, at most 20 files and 8 MB together, and at most 2 MB for the page. The kind of file must fit the place, and its content decides what it is, so a text file named as a picture is refused.
- Files in the folder of a bot group are refused in every place, also through a link, and so for pictures as well. What a group shares came from its chat.
- A file that does not come along is an error that names the file and the reason. Local scripts, stylesheets and embedded pages are not taken in, and the error says to write them into the page.
- The policy of a visual allows sound and video from the page itself (`media-src data:`), and none from the network.

## Alternatives considered

- **Finding `url()` with a regular expression**: it also finds the ones in texts and comments, and misses other ways of writing it. `github.com/tdewolff/parse/v2` is a maintained lexer in Go without dependencies.
- **Showing the visual with a warning about what is missing**: the agent would have shown an incomplete page before it could correct it.
- **Taking in local scripts and stylesheets**: they may name further files, relative to their own folder. An agent that writes the page can write them into it.

## Consequences

- A visual with a video is small or refused, as the page stays under 2 MB.
- A path in CSS with a backslash is refused with a word about it. Pictures in `image-set()` without `url()` are not found.
- The tool's answer counts `files` where it counted `images`.

## Verification

`TestVisualTakesInWhatItShows`, `TestVisualSaysWhichFileItRefuses`, `TestVisualToolKeepsGroupFilesOut`, and the tests of the limits.
