### Chat

- A message that is too large for the host fails with the reason, and no longer keeps being sent again while the messages after it wait.

### Command line

- `kaji run` ends with the reason when its request is too large for the host. Before, it went on sending it without end.
