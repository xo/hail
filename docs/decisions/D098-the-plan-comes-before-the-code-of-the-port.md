# D98. The plan comes before the code of the port

Status: Decided.

The maintainer accepted this on 2026-12-26.

magic D24 and okage made this rule for their ports, because the rules for
following upstream touch every file, and a file written before them follows
other rules.

No code of the port is written before a maintainer accepts the decisions that
it needs. The maintainer accepted D99 to D103 and D106 on 2026-12-26, so phase 1
can start. An open question at the end of `docs/TMUX-PLAN.md` still stops the code
that depends on it. The tools that check the port are not code of the port: the build of
C tmux, `guests/tmux/internal/cmd/regress` and `guests/tmux/internal/cmd/ledger`. A throwaway program
that answers a question of the plan is not code of the port either, and it is
not committed.
