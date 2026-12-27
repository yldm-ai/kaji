# Agent Note: A large change builds only the diffs on screen

Status: implemented

## Problem

The Changes view built the diff of every changed file at once, and the phone a tab and a row of each. A code generator, a formatter or an unpacked dependency easily changes thousands of files. Measured without a window on a 4-core machine, 1,000 files took 11.5 s to open and 1.3 GB, 3,000 files 22.7 s and 2.1 GB, and going once through the diffs of 3,000 files took 48 s. Larger changes did not open in any useful time.

## Decision

A change of more than 200 files is a list that builds only the diffs near the viewport. The phone's row of tabs and its list of files always are. A change of 13 to 200 files keeps the stack with the header of every file, and builds the diffs near the viewport and that of the chosen file; the others are empty boxes of the height they had. Up to 12 files, every diff is built.

What relied on every diff being built still works:

- Choosing a file in the tree, the next and previous file, and the way back to the top go to a row of the list.
- The next and previous change first look among the diffs that are built. When there is none that way, the list goes to the next file with changes, where the key then finds them.
- In the stack, a key that comes to a diff that is not built has it built, and goes on to its change by itself once the diff reports it. It never passes over one on the way to a diff that is built further away.
- A diff that comes back into view starts at the height it had, so nothing moves under the reader.

30,000 files now open in 0.3 s with 78 MB, and going through the diffs takes as long as with 200.

## Alternatives considered

- The list for every change: small changes are the common case, and there a jump between changes should not depend on what is on screen. The stack keeps the place of every file, so there the jump takes one press.
- Cutting the change off after some number of files: a reviewer would miss files without a way to reach them.
- A faster answer of the daemon: 30,000 files take it about 10 s, nearly all of it inside git, which has to read both sides of every file. There is nothing of ours to save.

## Consequences

In a change of more than 200 files, going to a change far away by key takes one more press, since the first one brings its file into view.
