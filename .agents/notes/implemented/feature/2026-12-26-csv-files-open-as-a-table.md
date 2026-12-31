# Agent Note: CSV files open as a table

Status: implemented

## Problem

Agents often leave their results as CSV. Kaji showed such a file as plain text, where columns do not line up and a quoted cell with a line break falls apart. Workbooks already had a grid.

## Decision

- `.csv` and `.tsv` get a preview like Markdown and HTML have (`state.PreviewKind`), with the text under Source. The choice is remembered for the file type, as for the others.
- `internal/content/delimited` reads the text with `encoding/csv`, tolerant of stray quotes and of records of different lengths.
- **The separator is found, not assumed.** Where the comma is the decimal mark, programs write a CSV with semicolons. The first 20 records are read with each of `,` `;` tab and `|`, and the one that gives the most records the same number of fields wins. A TSV always uses tabs.
- The first record gives the titles. Columns of numbers stand at the right. A cell longer than its column shows its whole text as a tooltip.
- **A search match selects its cell.** Search in all files and the phone's search in a file point to a line and a column of the text. The table finds the cell they are in, so opening a table instead of the text loses nothing there.
- **A table shows its first 2000 columns** (`tableColumnLimit`), and a line above it says how many of how many. A column that is not in view still takes 6 kB, because a `datatable.Column` holds four styles by value, so a file of 0.9 MB with one line of 900,000 commas took 5.6 GB. A search match in a column that is not shown opens the source at the match, for this file only, as the choice for the file type stays.
- **Reading reserves no more cells than can still come**: the separators and line ends of the text bound them. A long line beside short ones otherwise reserves its length for many lines.

## Alternatives considered

- **Open CSV in the workbook viewer**: that one edits and saves through the workbook library, which would rewrite quoting and separators of the whole file.
- **Edit cells in the table**: the text under Source can be edited, and a change there keeps the rest of the file as it is.
- **A limit on the number of rows**: the table only builds the cells in view, and files too large to open are already refused.
- **All columns, with less memory for each**: only NSGo can make a `datatable.Column` smaller, and a million columns are nothing to scroll through.
- **The source instead of a table for a very wide file**: one long line, often a broken one, would hide the table of all the others.

## Consequences

- A file without titles shows its first record as titles.
- The cells past column 2000 are only in the source, on phones too, which use the same view.
- Replace works from the find bar as before, on the text.

## Verification

`TestParse` covers separators, quotes, line breaks and unequal records, `TestFind` and `TestTableSelectsASearchMatch` the way from a match to its cell, and `TestTableColumns` widths and alignment. `TestParseTakesMemoryForTheCellsThereAre` and `TestAWideTableTakesLittleMemory` bound what a small file with a long line allocates, and `TestAWideTableSaysWhatItLeavesOut` covers the line above the table and a match past the last column shown. `TestKajiTableFiles` and `TestKajiPhoneTableFile` open files in the app.
