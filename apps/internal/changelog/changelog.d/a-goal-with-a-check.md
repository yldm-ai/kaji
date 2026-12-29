### Bots and automation

- A goal can have a check, such as the project's tests: `kaji session goal set <session> "Fix the login" --check "go test ./login"`. When the session says it is done, Kaji runs the check itself, sends a failure back to the session, and asks you after three failures in a row.
