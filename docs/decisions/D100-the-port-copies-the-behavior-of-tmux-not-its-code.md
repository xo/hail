# D100. The port copies the behavior of tmux, not its code

Status: Decided.

The maintainer decided on 2026-12-26 that the port has a structure of its own,
as magic D34 decided for libmagic. The Go code is designed as Go: its own
types, functions, files and packages. What must match is the behavior. For the
same commands, keys and bytes, the port gives the result of the reference
(D108).

The C code stays the specification, with the manual and the scripts. When a
behavior is not clear, the C code decides it and the reference shows it.

A commit of upstream is ported by its effect. The question for each commit is
how the behavior of tmux changed, and the Go code changes to match.

## What this costs, and what pays for it

A diff of upstream does not show where the Go code changes. tmux had 208 to 302
commits in each month from October to December 2026, without the merges.
libmagic had 90 in 5 months. So the project needs these things from the start:

- A table that names the part of the port for each area of the C code (W271 in
  `docs/BACKLOG.md`).
- A comparison of the port with the reference on the same input (W272), because
  the scripts do not cover every behavior.
- A list of everything that a user can name (W273).

An agent proposed the other choice, one Go file for each C file and one Go
function for each C function, as okage does. GPT-6 Astra and Gemini 3.1 Pro
advised it too. The maintainer chose the behavior.
