### Chat

- A file larger than 16 MB is refused as soon as you attach it. Before, files of up to 50 MB were sent first and only then refused.

### Command line

- A request that is too large for the host, such as a long recording for `kaji speech transcribe`, now fails with the reason instead of ending the connection.

### Connected computers

- The list of hosts from your SSH configuration no longer keeps missing a host's address after `ssh` failed to look it up once.
