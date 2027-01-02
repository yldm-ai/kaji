# Agent Note: Formulas of strangers run within limits

Status: implemented

## Problem

Kaji calculates the formulas of a workbook whose results the file lacks: when it opens the workbook, before it saves an edited one, and for the viewer (`Load` and `Reading` in `apps/internal/content/office`). `calculationTime` allows five seconds for that, but inside one process it can be looked at only between two formulas. Nothing can interrupt `CalcCellValue`, and a Go program cannot recover from running out of memory.

With excelize v2.11.1 a workbook of a few kilobytes was enough to hang the app, to take all its memory, or to be refused as damaged because of one `QUARTILE` over empty cells. These are GHSA-qf2q-rc6x-4rhh, GHSA-696p-p8vv-3jjf, GHSA-3gf9-fm9h-4f37 and GHSA-9fc3-xhx7-xwxh. All four reach Kaji. Four more advisories, published like these between 2026-11-12 and 2027-01-01, concern `GetComments`, `GetShapes`, `GetEmbeddedObjects` and the default font, which Kaji never calls, directly or through excelize.

## Decision

- `apps/go.mod` requires excelize at commit 05060f1b4e7f, which has the fixes of all eight advisories. They name 2.11.2 as the fixed version, and it is not released. **Once it is, `apps/go.mod` must go back to a released version.**
- `formula_limits_test.go` keeps a small sample of each fault. Every sample runs in a process of its own that is killed after 30 seconds and that the system refuses more than 512 MB, so an older excelize fails the test and leaves the computer alone.
- The limit is `RLIMIT_AS`, set to the address space in use plus 512 MB. macOS refuses a limit below what is in use, which is hundreds of gigabytes in every process. `TestFormulaMemoryLimitHolds` takes twice the limit and must fail, since the other tests prove nothing without it.

## Alternatives considered

- **Waiting for 2.11.2**: no commit to go back from. The faults are public, with samples, and no date is known.
- **`GOMEMLIMIT` for the tests**: one variable and no system call. It only makes the garbage collector work harder and refuses nothing.
- **Calling `CalcCellValue` in a goroutine and leaving it behind after five seconds**: the app would go on, but the goroutine keeps its processor and its memory, and it shares the workbook with the code that goes on.

## Consequences

- The samples of the advisories end within milliseconds and show an error value as in Excel, and the rest of the workbook opens.
- The fixes do not bound every calculation: a single formula can still take longer than `calculationTime` or more memory than there is. On computers [a process of its own](../architecture/2027-01-02-formulas-are-calculated-in-a-process-of-their-own.md) keeps that away from the app. On phones and in browsers it is open.
- Kaji shows some cells differently. According to the commits of excelize this is what Excel shows; it was not compared with Excel itself: the zero section of a number format applies, so an accounting format shows "-" for 0; `#.##` has no leading zero; dates of a workbook that counts from 1904 are right in custom formats; times round to what their format shows. Several functions give other results, among them `NPV` and `HARMEAN` over ranges, `SEC`, `UNICODE` and `TIME`.
- OSV does not list these advisories, so `make vulnerabilities` passes with v2.11.1 too. The tests are the evidence.

## Verification

With v2.11.1 all 27 samples fail, by the deadline, the memory limit or a wrong result, and with the new version all pass. A workbook with 46 number formats, 24 values and 65 formulas, once with each date system, was shown and saved with both versions: the saved parts are the same byte for byte, and what is shown differs only as described above.
