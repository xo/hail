# The YAML cases of brush

The files here are the YAML test cases of brush, copied without change from
`brush-shell/tests` of the release of brush that `docs/PORT.md` pins. brush is
under the MIT license, and `LICENSE` holds its notice.

- `cases/compat` holds the cases that brush runs under bash, as an oracle, and
  compares with brush. hail compares them with the golden files in
  `../golden` instead (D25).
- `cases/brush` holds the cases of brush alone. Each gives its expected output
  in the case, and runs with no bash.
- `utils/process-helpers.sh` is the one helper that a case reads, through the
  field `source_path`.

Do not edit a file here. Copy the files again when the pin moves, and record
the golden files again.
