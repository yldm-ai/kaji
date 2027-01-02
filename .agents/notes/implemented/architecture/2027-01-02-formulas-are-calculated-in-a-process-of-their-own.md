# Agent Note: Formulas are calculated in a process of their own

Status: implemented

## Problem

Kaji calculates the formulas of a workbook whose results the file lacks. A calculation in excelize has no upper bound on time or memory, and the caller cannot interrupt it. `calculationTime` was looked at only between two formulas, and a Go program cannot recover from running out of memory, so one formula in a small file could hang the app or end it. [The update of excelize](../bug-fix/2027-01-02-formulas-of-strangers-run-within-limits.md) fixed the published cases and not this.

## Decision

- **On computers the app starts itself once more to calculate.** `office.AnswerFormulas` comes first in `main`, beside `sshtunnel.AnswerSSH`. With `KAJI_ANSWER_FORMULAS` in its environment the process calculates and ends, and no interface starts. One process calculates all formulas of a workbook.
- **It starts only for formulas that excelize must calculate.** A workbook without formulas, with saved results, or with only the sums that `evalSimpleFormula` knows starts none.
- **Five seconds for everything.** `calculationTime` covers the start of the process, opening the workbook there and all formulas. Then the process is killed, and `Load` and `Reading` return only after it has ended.
- **2 GB of memory**, which the process sets for itself before it reads anything of the workbook. When that fails it calculates nothing. The garbage collector works harder from 1.5 GB on.

| System | Limit |
|---|---|
| macOS, Linux | `RLIMIT_AS`: the address space in use at the start plus 2 GB, since macOS has hundreds of gigabytes in use in every process |
| Windows | a job object with `JOB_OBJECT_LIMIT_PROCESS_MEMORY`, which counts committed memory |
| iOS, Android, browsers | none, see below |

- **The results that arrived stay, and every other formula shows as its text.** This is so after the deadline, a crash, too much memory, a process that does not start and an answer that is not understood. Kaji must never calculate in the app instead, since that would remove the limits.
- **Input and output are pipes.** The edits, the cells and the workbook go in, as `encoding/gob` and bytes. A line for each cell comes out, in order: the result in Go quotes, which keeps every byte, or nothing. The app takes at most 1 MB for a result and 64 MB for a workbook, and stops at the first line that is not written like this. No file is written, and no argument names the workbook.
- **The input stays open until the results are there.** When the app ends, however it does, the pipe closes and the process ends itself.
- **A program that does not call `AnswerFormulas` starts nothing** and shows formulas as text, so a forgotten call cannot open a second window. `TestClientsAnswerFormulas` finds every client on computers that links the package without that call. Tests of clients make it in `fixture.Main`.
- **Only the program that runs is started.** On Linux that is `/proc/self/exe`, which stays the running file after an update. Elsewhere the file must be the one that was there at the start. When another has taken its place, formulas show as text until the app starts again: an older version would not know the variable and open its window.
- `Reading` calculates once. Before, the `Load` inside it calculated results that nobody saw.

## Why 2 GB

excelize needs about 400 MB for each million cells it opens, and the collector lets the heap grow beyond that. On an M-series Mac a sheet of 200,000 rows and 11 columns takes about 5 seconds of processor time just to open, and peaks at 1.5 GB. What needs more does not get results within `calculationTime` either, so a higher limit would help no workbook.

## Alternatives considered

- **Limits and cancellation in excelize**: the best place, and phones and browsers would have them too. It means a check in every loop and allocation of several hundred functions, in a fork until they are taken over.
- **Refusing functions or large arguments before the calculation**: no process. The list would have to know every function, and ordinary operators can grow a result as well.
- **A goroutine that is left behind**: it keeps its processor and its memory.
- **`kaji-cli`, which is bundled with the apps**: a small program that starts faster. It would link excelize only for this, and development builds and Studio do not always have it beside them. The app is always there.
- **An `init` function in the office package instead of a call in `main`**: nobody could forget it. Importing a package would then take over the process, and `AnswerSSH` already has the other form.
- **A process that stays for the next workbook**: saves its start. One workbook could leave it with little memory for the next, and it would need to be watched.
- **A process for each formula**: one that fails would cost only itself. Every formula would open the workbook again.

## Consequences

- Opening a workbook whose formulas have to be calculated takes longer by the start of the process, and the workbook is opened a second time there.
- A workbook with edits was opened before the five seconds began. Now they include opening it again in the process, so after an edit in a sheet of some 200,000 rows or more, formulas can show as text where they had results.
- One formula that takes too much costs the results of those after it, as one that took five seconds did before. A formula that crashes excelize no longer keeps the workbook from opening.
- **Phones and browsers let no app start a process, so they calculate as before, without these limits.** Only excelize can close this gap.
- Saving a workbook with edits still waits for results that the file does not get, now for five seconds at most.

## Verification

- `formulas_process_test.go` puts a calculation that hangs, takes memory, crashes, ends the process or writes nonsense in the place of excelize, in the real process. Without the memory limit, without the kill at the deadline, or without the end together with the app, a test fails.
- `TestFormulasMatchExcelize` compares results from the process with those of excelize in the test itself: number formats, errors, references across sheets, edits and unformatted values.
- The limit on Windows is compiled and was never run.
