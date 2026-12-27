# Agent Note: The data file in Settings

Status: implemented

## Problem

`kaji daemon export` and `kaji daemon import` move everything to another computer, but only on the command line. A person who only uses the app did not find them, and the import also wants the daemon stopped first, which the app starts again by itself.

## Decision

- Settings > Daemon has one row "All data" with Export and Import. Both run the CLI that runs the local daemon, so there is one implementation of the file, and the version that reads it is the one that uses the data afterwards. The password goes to the command on standard input.
- Export asks for a password twice and then where to write. It writes beside the chosen name and renames at the end, so a file the user agreed to replace stays when the export fails.
- Import first runs the new `kaji daemon import <file> --check`. It decrypts only the manifest and says when, by which Kaji and on which computer the file was made, while the daemon goes on. Only the confirmation after it stops the daemon, brings the file in, and starts the daemon again however that ended.
- "The other computer no longer runs Kaji" is `--moved`, and is offered only for a file of another computer. The result names what was stopped and the project folders that are missing, and offers the undo.
- The import is possible only with a daemon the app started or one that is stopped. For another one the row names the command.

## Alternatives considered

- A request to the daemon that exports and imports: it cannot replace its own data while it runs, and a remote client could take all saved keys with one call.
- Bringing the file in without `--check`: a wrong password or a file of a newer Kaji would show only after the daemon was stopped.
- Reading the manifest in the app: it would add age and the format to the app, with a second place to keep compatible.

## Consequences

- The app has no list of earlier imports. The undo is on the page that ends an import, and later on the command line.
- `--check` does not read the whole file. A file that was cut off shows it only at the import, which changes nothing then.

## Verification

- `TestRefusedFiles` and `TestCLIDaemonDataFile` cover `--check`, the latter beside a running daemon.
- `TestKajiDataFile` runs the app with its own daemon process: export, a wrong password, the file of another computer with a schedule and a missing folder, and the undo.
