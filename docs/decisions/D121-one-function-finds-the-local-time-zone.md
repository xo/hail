# D121. One function finds the local time zone

Status: Decided. The maintainer accepted this on 2026-12-27.

`LoadZone` of package `applet` finds the time zone for the applets, for the shell
and for the guest `python3`. It reads `TZ`, and then `/etc/localtime`. Before
2026-12-27, the shell had a second reader of `TZ`, and Python had none.

- Windows has no `/etc/localtime`. The part `Zone` of `Host` gives the zone that
  Go reads from Windows there. The names, such as EST and EDT, come from the
  table of Go. Go uses the rules of this year for each year. A run in the
  browser has no such part, and stays in UTC.
- A `TZ` that names no zone is UTC under the letters at its start, as in glibc.
  A shell without `TZ` uses the zone of the system.
- The C library in go-python knows no zones, and go-python has no way to give it
  one. So hail replaces the functions of the module `time` before the program
  runs. The classes of `datetime` call the C library themselves, and they refuse
  a new attribute. hail changes the dictionary behind each class when the
  program imports the module, before any code uses it.
- `zoneinfo` gets the database of Go as files that hail makes when the program
  asks for them. Go already builds that database into hail. A file repeats
  the changes of the clock that Go knows, and has the rule for the later years.

The other way for Python is a copy of the C code of the two modules in Python. The
library of CPython holds one for `datetime`. On 2026-12-27, its import took 77 ms
in this build, and that of the C code with the change 5 ms. One addition took
50 microseconds, and 3 with the C code.
