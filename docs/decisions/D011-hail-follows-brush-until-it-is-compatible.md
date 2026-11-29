# D11. hail follows brush until it is compatible

Status: Decided. Amended by D34.

The maintainer decided on 2026-11-28 that hail follows brush, and the release
of bash that brush follows, until hail is compatible with brush. The YAML cases
of brush, the differential tests and the fetched tests of bash all use that
one release. W3 found on 2026-11-28 that it is bash 5.3, and
[PORT.md](../PORT.md) holds the pins.

When hail reaches a high enough compatibility, the maintainers will consider
following GNU bash directly. From then on, hail no longer takes the changes of
brush. The level that counts as high enough is not set.
