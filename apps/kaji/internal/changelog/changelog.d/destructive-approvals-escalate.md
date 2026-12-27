### Connected computers

- Low-risk permission requests (including ACP file reads and `git -C` lookups) and routine asks in dispatched sessions now settle immediately without waiting on the five-second control tick, while destructive requests are marked destructive and escalated immediately ahead of routine webhook backlogs.
