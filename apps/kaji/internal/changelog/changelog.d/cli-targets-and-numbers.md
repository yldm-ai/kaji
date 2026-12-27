### Command line

- `kaji` commands act on nothing you did not name: an empty `--cwd`, `--permissions` or terminal ID is refused, and so is a title that is also the start of another session's ID, or `kaji cloud pool enable` for another computer.
- `--format yaml` and `--output-schema` print large whole numbers exactly.
- `kaji permit ls` shows the whole command or file a request is for, not the agent's description of it.
