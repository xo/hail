# Snapshots of brush-parser

The files in `snapshots` are the snapshot tests of brush-parser, copied
without change from the release of brush that `docs/PORT.md` pins. They come
from `src/snapshots` and `src/parser/tests/snapshots` of the crate. The 8
files in `src/parser/snapshots` are not copied: no test of brush reads them,
and they use an old name for a field. brush is under the MIT license, and
`LICENSE` holds its notice.

Each file holds the tree, the tokens or the parts of a word that brush-parser
gives for one input, written in RON by serde. The tests of the package
`syntax` write what hail gives for the same input in the same form, and
compare the two. Do not edit a file here. Copy the files again when the pin
moves.
