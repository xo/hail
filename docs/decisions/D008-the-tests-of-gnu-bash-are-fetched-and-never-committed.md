# D8. The tests of GNU bash are fetched and never committed

Status: Decided. Amended by D25.

hail is under the MIT license. The tests of GNU bash, `tests/*.tests` and
their `*.right` files, are under the GPLv3. A folder or a separate module does
not change the license of a file in it.

So the repository never commits a file from GNU bash. A test fetches a pinned
release of bash, checks its hash, and unpacks it into a directory that git
ignores. It runs the tests from there, and skips when it cannot fetch.

The YAML cases of brush are under the MIT license. hail copies them, and keeps
the notice of brush beside them.

Gemini, DeepSeek and Astra each proposed this on 2026-11-28. Astra added that
the separate license holds for any copy that hail hands out, so a release
archive of hail holds no file of bash either.

The maintainer confirmed this decision on 2026-11-28.
