# Agent Note: Old Excel workbooks open in the preview

Status: implemented

## Problem

A `.xls` file, the binary format of Excel before 2007, showed nothing but "binary file". Banks, authorities and older programs still export it.

## Decision

- **The file becomes an `.xlsx` one in memory, which the viewer of workbooks shows.** Sheets, search, copying and zoom work as with every workbook, and there is no second viewer.
- **`github.com/kardianos/xls` v0.1.0 reads it** (Apache-2.0, pure Go, only `golang.org/x/text` behind it). It is made for files from strangers: damaged ones give an error, memory and time are bounded by the size of the file, and it is fuzzed. `excelize`, which Kaji has already, writes the other file.
- **It is only read.** Writing the old format would lose what the reader does not know. The document has no editor and is never written.
- **Values, number and date formats, merged cells, sheet names and hidden sheets come over.** Columns get the width of their text. A file with a password and one from before Excel 5 say that they cannot be shown.
- **An `.xlsx` file under the old name opens too**, as many programs export that.

## Alternatives considered

- **`github.com/xo/ivy/msxls`** (MIT): draws charts, colors and pictures too, but only as finished pages for paper, brings its own fonts and layout, and gives no cells. Text in a page could not be searched or copied, and it changes daily at the moment.
- **`github.com/extrame/xls`**: the original of the chosen module. It panics on damaged files.
- **Asking the user to convert the file**: LibreOffice for a look at a table.

## Consequences

- Fonts, colors, charts, pictures and links are missing in the preview.
- `.doc` and `.ppt` still have no preview.

## Verification required

`TestWorkbookFromXLS`, `TestMediaKind` and the app scenario `TestKajiOfficeDocuments`.
