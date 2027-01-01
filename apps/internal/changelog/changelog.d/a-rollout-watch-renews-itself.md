### Command line

- `kaji rollout watch` that runs in a release goes on in the daemon's newer version by itself once it is six hours old, between two rollouts. One that runs in a development build still has to be started again by hand. `kaji rollout status` shows the version of the watch and why it refused a newer one.
