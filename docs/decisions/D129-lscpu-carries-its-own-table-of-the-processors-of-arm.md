# D129. lscpu carries its own table of the processors of ARM

Status: Decided.

A processor of ARM gives numbers for its company and its model, and no name. `lscpu` of util-linux
has a table that turns the numbers into names. That table is under the GPL, so hail cannot
copy it (D8). The maintainer decided on 2026-12-27 that hail keeps a table of its own.

## The rules

1. The table is in `applets/lscpu/arm.go`. It comes from public documents only: the description of
   the register `MIDR_EL1` and the manuals of the cores by Arm, and the file
   `llvm/lib/TargetParser/Host.cpp` of LLVM.
2. Nobody reads the table of util-linux to add an entry. The comment above the table names each
   source.
3. A number that is not in the table has no name. `lscpu` then shows the number, as util-linux
   does for a number that it does not know.
4. The table is shorter than that of util-linux. A test that compares the two leaves out the names
   that hail does not have.
