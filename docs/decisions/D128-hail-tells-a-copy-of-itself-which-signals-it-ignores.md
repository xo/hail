# D128. hail tells a copy of itself which signals it ignores

Status: Decided.

`trap '' USR1; nice sh -c 'kill -USR1 $$'` must print nothing and go on, because a program
inherits an ignored signal. When `nice` runs as a process of hail, that process is a build of
hail. The runtime of Go replaces the action of every signal at its start, before any code of
hail runs. Only SIGHUP and SIGINT stay ignored. So a build by Go cannot see that SIGUSR1 was
ignored, and starts `sh` with the default action. The maintainer decided on 2026-12-27 that
hail passes the list on.

## The rules

1. When hail starts a copy of itself and ignores a signal other than SIGHUP and SIGINT, it adds
   the variable `HAIL_IGNORED_SIGNALS` to the environment of the copy. The value is the process
   ID of hail and the numbers of the signals, as in `1234:10,12`.
2. The copy reads the variable at its start, before it runs any other code of hail, and removes
   it. So no program of the copy gets the variable, and `env` does not show it. This is at
   start-up, so rule 4 of AGENTS.md allows it.
3. The copy uses the list only if the process ID is that of its parent, or its own after
   `exec`. A variable that another program left in the environment has no effect. The first
   process of a new PID namespace cannot see its parent, so it does not use the list.
4. A build by TinyGo reads the action of each signal from the system. It removes the variable and
   does not need the list.
5. A hail that another program started still cannot know which signals were ignored.

The variable gives a user nothing new. A user who can set it can also ignore the signal.
