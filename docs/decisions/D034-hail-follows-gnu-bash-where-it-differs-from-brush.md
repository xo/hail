# D34. hail follows GNU bash where it differs from brush

Status: Decided. Amends D11. Amended by D43.

The maintainer decided on 2026-11-29 that hail follows GNU bash 5.3 where
bash and brush differ, and that the work goes on until hail passes the tests
of GNU bash wherever it can. This answers open question 1 of
[PLAN.md](../PLAN.md). On that day hail passed 3,623 of the 3,865 YAML cases
of brush, and matched bash in 31 of the 86 files of the tests of bash.

- The parser stays a port of brush-parser (D5). Where bash reads a script
  differently, hail departs from brush, and `syntax/brush_test.go` and
  docs/PORT.md list each departure with its reason.
- hail adds the features of bash 5.3 that brush lacks, such as the command
  substitution `${ cmd; }` (W42), and reads a process substitution that
  starts a word as bash does (W41).
- The tests of GNU bash (W14) are the measure. The YAML cases of brush stay
  as tests, with the golden answers of bash (D25).
- hail no longer takes the changes of brush by default. A later fix in
  brush is ported only when it brings hail closer to bash.
