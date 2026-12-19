# D62. jq is an applet on gojq

Status: Decided. Amends rule 2 of D47 for this applet only.

The maintainer decided on 2026-12-19 that `jq` is an applet, with the same
exception to rule 2 of D47 that `awk` has. Rule 2 keeps out a command that
interprets a language. `awk` runs GoAWK (D60), and `jq` runs gojq, a jq in
pure Go under the MIT license. W158 holds the work.

## The rules

- The applet `jq` follows jq 1.8 for its flags, its messages and its exit
  statuses, where gojq allows it. Where gojq gives another answer than jq,
  the applet gives the answer of gojq, and its YAML cases say so.
- The applet keeps every rule of an applet (D49) and rules 12 and 14 of
  AGENTS.md. It reads its environment, its files and its clock through the
  invocation, through the options of gojq, such as `WithEnvironLoader`.
- hail imports the module of gojq when its options are enough for these
  rules. If they are not enough, hail keeps a copy of gojq in the
  repository in the way of D60, and this decision names the copy.

## Why

Scripts and CI jobs use `jq` to read JSON more than any other tool outside
coreutils. gojq is mature, pure Go, and takes the input and the programs of
jq.
