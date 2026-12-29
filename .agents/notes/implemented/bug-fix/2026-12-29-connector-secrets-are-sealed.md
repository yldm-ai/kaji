# Agent Note: The secrets of a bot's connectors are encrypted

Status: implemented

## Problem

The tokens, app secrets and webhook keys of bot connectors were saved as they are in `kaji.db`, unlike all other secrets of the daemon. SQLite had made that file readable for every user of the computer. Only the mode of the home folder kept others out, and a copy of the database gave the secrets away.

## Decision

- `secrets.Service` seals a value for a column of another table with the host key (`Seal`, `Open`). The name of the connector is part of the seal, so a value copied to another row does not open.
- The bots seal the secret before they save a connector. It stays in its column, because the connector and its secret are then saved, replaced and deleted in one step, which a second table would not give.
- When the bots start, they seal what earlier versions saved. SQLite overwrites the old values during that change, and the write-ahead log starts again, so nothing of them stays in the files.
- A secret that cannot be sealed, for example because the disk is full, is used as it is and tried again at the next start.
- An edit without a new secret is refused while the saved one cannot be read, instead of making a new webhook key that the other service does not know.
- The database and its log get mode 0600 whenever they are opened.

## Alternatives considered

- Moving the secrets to the table of the other sealed values: saving a connector would then take two steps, and deleting a bot would have to find them.
- `VACUUM` after the change: it writes the whole database again, which can take long, for pages that an earlier edit of a connector may have left behind.

## Consequences

- Export and import work as before, because the file for another computer holds the host key as well. Older files are sealed at the first start after the import.
- Backups of the database from before the change still hold the old values, with mode 0600, until they are replaced. A secret that was changed before this version may also stay in an unused page of the database.
- An earlier version cannot use the sealed values. After going back to one, the secrets have to be entered again.
