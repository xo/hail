# brushref

`brushref` prints what brush-parser makes of each input, so that the tests of
the package `syntax` can compare the port with brush-parser itself. It is a
Rust program, and it is not part of hail. `Cargo.toml` pins brush-parser to
the release that `docs/PORT.md` pins, and pins insta to the release that wrote
the snapshots of brush-parser, so that the RON it writes is the same.

CONTRIBUTING.md, under Comparing the parser with brush-parser, says how to
build it and run the tests.
