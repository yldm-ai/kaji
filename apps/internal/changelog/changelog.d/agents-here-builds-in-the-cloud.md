### Cloud and deploy

- Agents can stay on your own computers, with your subscriptions, and build and test on cloud nodes: `kaji sandbox run -- go test ./...` sends the checkout as it is, and brings back the output and the exit code. A broken connection or a sleeping computer does not stop the command. `placement.builds_elsewhere` makes sessions do so by themselves, and `cloud_pool.overflow_only` gives nodes a session only when none of your computers has room.
