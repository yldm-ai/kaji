### Command line

- `kaji delete`, `kaji loop stop` and `kaji mcp import` say what they already did when one of several items fails, and how many are left.
- `kaji prompt edit` stops when it cannot read the saved prompt, instead of opening an empty one that would replace it.
- `kaji review --wait` ends with an error when the review is no longer in the list, instead of waiting forever.
- `kaji bots group memory` refuses an empty `--set` or `--append`, and both together.
- The terminal commands take a terminal whose title is exactly what you typed before one whose ID only starts with it.
