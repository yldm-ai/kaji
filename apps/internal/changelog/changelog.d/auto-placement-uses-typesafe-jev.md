### Connected computers

- Automatic placement (`--on auto`) now defaults to TypeSafe Jev (`jev-latest`), passing task locality constraints (`bw` credentials, local files, Windows, iOS Simulator, Gitea intranet) and live host CPU, memory, and free slots so pure-code work routes to cloud nodes while constrained tasks stay pinned to the matching local computer, with explicit logged reasons whenever placement falls back to deterministic rules.
