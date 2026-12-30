# D41. hail gives the loadable builtin strmatch, and follows a Big5 locale

Status: Decided. Amended by D132.

The maintainer decided on 2026-11-30 that hail passes the tests
glob-bracket and glob-test of bash 5.3, which need two things that hail
did not have.

## strmatch

glob-bracket builds a loadable builtin `strmatch` in C, loads it with
`enable -f ./strmatch.so strmatch`, and compares bash's matcher with the
`fnmatch` of the C library. The builtin is about ten lines that call the
internal `strmatch` of bash with `FNM_PATHNAME`, `FNM_PERIOD` and
`FNM_EXTMATCH`. A pure Go shell cannot load C code (rule 2 of AGENTS.md).

- hail holds a built-in `strmatch`, hidden until `enable -f FILE strmatch`
  turns it on, when FILE exists. hail never reads FILE. Any other
  `enable -f` fails as before.
- While it is on, `enable`, `type`, `help` and `compgen -b` show it, and
  `enable -d strmatch` turns it off.
- The module `pattern` has the mode bits `PathName` and `Period`, which
  follow `FNM_PATHNAME` and `FNM_PERIOD` through a port of `sm_loop.c` of
  bash. `MatchPath`, which GLOBIGNORE uses, goes through the same port.

## Big5

glob-test runs part of its cases in the locale `zh_TW.big5`. A character
of Big5 is one byte, or a lead byte from 0x81 to 0xFE and a trail byte, and
a trail byte can be `\` or `|`.

- hail reads the codeset from `LC_ALL`, `LC_CTYPE` and `LANG`. A name with
  "big5" in it, in any case and with any `-` or `_`, is Big5. Big5-HKSCS is
  not.
- In a Big5 locale, the parser, patterns, globbing, `${#x}`, substrings,
  case changes, field splitting and `read` count Big5 characters, and
  `$'\u…'`, `echo -e`, `printf` and `${x@E}` write Big5.
- The module `pattern` has the mode bit `Big5` and a table made from the
  BIG5 charmap of glibc 2.44, 13,911 characters.
- hail does not check whether the system has the locale, and prints no
  warning about one that is missing. For the signs in a number, hail does
  check it since 2026-12-30, still without a warning (D132).

## Where hail still differs

- bash converts `$'…'` when it parses a line, and hail when it expands the
  word. They differ when the locale changes earlier on the same line.
- In a plain assignment such as `x=α` in Big5, bash stores an extra
  backslash. hail does not copy that.
- When a blank comes before a multibyte character of IFS, bash splits as
  if the two were two delimiters, and hail as if they were one.
