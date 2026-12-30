### Phone

- Activity and All Sessions now match the control center's Needs input count, omit idle bot home sessions without pending questions from Needs input, resolve container-ID host names to readable host names, and show plain question or task text, host, and age on waiting cards and rows.

### Control center

- Idle bot home sessions with no messages or pending questions no longer report `waiting_input`, and stale `waiting_input` sessions with no open question automatically reconcile to done or archived on daemon startup and periodic wait checks.
