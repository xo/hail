# Port

This file names the release of brush that hail ports, the release of GNU
bash that hail follows, and where each part of brush goes in hail. W3 of
[BACKLOG.md](BACKLOG.md) wrote it on 2026-11-28. D11 holds why hail follows
brush.

## The pinned releases

### brush

| Field | Value |
| --- | --- |
| Release | `brush-shell-v0.5.0`, published on 2026-11-26 |
| Tag object | `fb37b00bc81218559ed9271376938133c334e9ba` |
| Commit | `c10a42388bced8949a905fb784040ca31eb1ae93` |
| Archive | `https://github.com/reubeno/brush/archive/refs/tags/brush-shell-v0.5.0.tar.gz` |
| Size of the archive | 1,633,198 bytes |
| SHA-256 of the archive | `c55a57d399112d5509b17518e756acb613886702bccfe9243ba2020a664fc066` |
| License | MIT, "Copyright (c) 2024 reuben olinsky" |

### GNU bash

| Field | Value |
| --- | --- |
| Release | 5.3, patch level 20, so `5.3.20(1)-release` |
| Archive | `https://ftp.gnu.org/gnu/bash/bash-5.3.tar.gz` |
| Size of the archive | 11,355,854 bytes |
| SHA-256 of the archive | `0d5cd86965f869a26cf64f4b71be7b96f90a3ba8b3d74e27e8e9d9d5550f31ba` |
| Signature | `bash-5.3.tar.gz.sig`, a good signature by the maintainer of bash, DSA key `7C0135FB088AAF6C66C650B9BB5869F064EA74AB`, made on 2025-07-30 |
| Patches | `bash53-001` to `bash53-020` of `https://ftp.gnu.org/gnu/bash/bash-5.3-patches/`, each with a good signature by the same key |
| Build | `contrib/build-bash.sh`, which checks the SHA-256 of each file |
| License | GPLv3 or later. The repository never holds a file of it (D8) |

The signature of the archive was checked on 2026-11-28, and again with those
of the patches on 2026-12-27, against `gnu-keyring.gpg` from
`https://ftp.gnu.org/gnu/`. The key is not certified by a key that this
project trusts. So the check proves that the archive matches what the GNU
keyring names, and no more.

### How brush chose bash 5.3

brush says that it targets bash 5.3 and later, in
`docs/reference/compatibility.md`. Two parts of brush use bash, and they pin
it differently:

- The YAML cases record no output. The harness of brush runs each case under
  brush and under a real bash, which brush calls the oracle, and compares the
  output, the errors, the exit status and the files in the directory. In CI,
  the oracle is the newest bash of Homebrew, so it is not pinned. 46 cases set
  `min_oracle_version`, most of them to 5.3.
- The run of the tests of bash itself, in `e2e/bash-tests`, builds bash from
  the tag `bash-5.3` of the git repository of bash, at the commit
  `b8c60bc9ca365f8261fa97900b6fa939f6ebc303`. It applies no patch.

hail took 5.3 at patch level 0, as the second part does, until 2026-12-27.
The archive above and that tag name the same release. Nobody compared their
files. The maintainer then decided to move the pin to 5.3.20 (W310).

hail does not run bash beside each case. It keeps the answers of the pinned
bash as golden files (D25), which W23 records.

### The patches of bash

On 2026-12-27, bash 5.3 had 20 official patches, and the pin has all of them.
Each one changes these parts:

| Patch | What it changes | SHA-256 |
| --- | --- | --- |
| 1 | `wait -n` with process IDs in POSIX mode takes only those processes | `1f608434364af86b9b45c8b0ea3fb3b165fb830d27697e6cdfc7ac17dee3287f` |
| 2 | bash no longer uses `shm_open` | `e385548a00130765ec7938a56fbdca52447ab41fabc95a25f19ade527e282001` |
| 3 | An index inside an index in arithmetic, as in `$((x + a[b[1]]))` | `f245d9c7dc3f5a20d84b53d249334747940936f09dc97e1dcb89fc3ab37d60ed` |
| 4 | `.` and `source` read a file of `/sys` whose size the kernel reports wrongly | `9591d245045529f32f0812f94180b9d9ce9023f5a765c039b852e5dfc99747d0` |
| 5 | `trap - INT` in a subshell of an asynchronous list no longer crashes | `cca1ef52dbbf433bc98e33269b64b2c814028efe2538be1e2c9a377da90bc99d` |
| 6 | A range of characters past ASCII follows `globasciiranges` | `29119addefed8eff91ae37fd51822c31780ee30d4a28376e96002706c995ff10` |
| 7 | `${ cmd; }` in a redirection keeps the redirections of the command around it | `c0976bbfffa1453c7cfdd62058f206a318568ff2d690f5d4fa048793fa3eb299` |
| 8 | Faster `$'...'` strings, and the null character of some locales | `097cd723cbfb8907674ac32214063a3fd85282657ec5b4e544d2c0f719653fb4` |
| 9 | SIGINT during the reverse search of the history no longer crashes | `eee30fe78a4b0cb2fe20e010e00308899cfc613e0774ebb3c8557a1552f24f8c` |
| 10 | `wait` no longer loops on a process that is not a child | `cf76f1cce2ea300c18bff9f002d21f280cc931acd17c28518110b93fe6e72569` |
| 11 | `mapfile -C` with a callback that unsets the array | `0298df8f5ea2a31d3be43ed7d269c5b3c7c342dd5b570bea7f64d66dcbbe7531` |
| 12 | A subshell that a signal ends early does not run the trap `EXIT` of its parent | `d71379b39bebaedaf123414414e77fb458a0a43b9ad3116594c6df7ca6754573` |
| 13 | A comparison of pointers in `read` | `042f9cda967e24bf4211944697441e93d06ff42b4b998629a98a1b249279f200` |
| 14 | `mapfile`, a correction of patch 11 | `bd4360b401d38507e358783dcad8536a99c6789f0d3a5bd0cfb8c4a34144696c` |
| 15 | `read` no longer writes before its buffer | `55b79ceee2fc27f6767eed697e939a7eb2fe2a28c01556bd75f18d581014f46e` |
| 16 | The size of a pipe on macOS, for here-documents | `9ea29b266b7d24cb34d0ff3f1c4631e4d527bfe2d1ef15d17cdb924bf31ef767` |
| 17 | The display of a prompt with multibyte characters | `443b927b45c1558ca72052410f8b8f6e5152b617ed707061a2781d4375b0d1c3` |
| 18 | The display of a prompt with more than 256 lines, or with a changed escape sequence | `ae715d76c50341d7d7095e9a8d2eeed1ca9546152c2ac7289206f90cf30ac697` |
| 19 | The names of variables hold only ASCII letters, on macOS too | `a25c581e4d0057dea3833918438a930e2e86ee4c6dc17fe15267b7f04cbc4e3d` |
| 20 | The display of the prompt after the terminal changes its size | `df217ed3a9122aa2286d9b67bbe348661b6a9db262b580c29150dae55d532896` |

No golden answer of the YAML cases changed from 5.3.0 to 5.3.20, apart from
the name of the release. hail followed bash with patches 3, 11 and 14 before
the pin moved. It follows patch 5 since then, and reports 5.3.20 as its
`$BASH_VERSION` (W310). `interp/upstream_compat_test.go` tests patches 1, 3, 5,
7, 11 and 14.

## What each part of brush holds

The counts are lines of Rust, with comments and tests, as `wc -l` counts
them. The rows of each table of modules add up to the count of its crate.

| Crate | Lines | What it holds | Where it goes in hail |
| --- | --- | --- | --- |
| `brush-parser` | 12,446 | The tokenizer, the parser, the AST, words, patterns, arithmetic, prompts | `syntax`, `arith`, `pattern`, `repl` |
| `brush-core` | 28,957 | The interpreter, expansion, variables, jobs, files, the platform layer | `interp`, `expand`, `arith`, `pattern`, `proc`, `vfs`, `repl`, `builtins` |
| `brush-builtins` | 9,513 | The builtins, one file each | `builtins` |
| `brush-interactive` | 9,660 | Three line editors, highlighting, the check for complete input, hooks | `repl`, through rline and transit |
| `brush-shell` | 2,811 | The program: arguments, configuration, events, commands shipped inside it | `main.go` with ox, `env` |
| `brush-test-harness` | 2,878 | The harness of the YAML cases | `internal/compat` |
| `brush-clap-adapter` | 613 | Arguments of builtins through clap | Not ported. ox parses arguments |
| `brush-winnow-args-adapter` | 557 | Arguments of builtins through winnow | Not ported. ox parses arguments |
| `brush-coreutils-builtins` | 207 | Builtins from uutils | Not ported |
| `brush-experimental-builtins` | 73 | Experimental builtins | Not ported |
| `brush-bundled-tests` | 88 | Tests of the commands shipped inside brush | Not ported |
| `brush` | 5 | A crate that names the others | Not ported |

### brush-parser

| Module | Lines | Holds | hail |
| --- | --- | --- | --- |
| `parser/` | 3,384 | The grammar on rust-peg and winnow, and its tests | `syntax`, by hand (D5) |
| `tokenizer.rs`, `tokenizer/` | 2,789 | The tokenizer, with here-documents and quotes | `syntax` |
| `ast.rs` | 2,559 | The abstract syntax tree | `syntax` |
| `word.rs` | 2,171 | The parts of a word | `syntax` |
| `pattern.rs` | 386 | Patterns and extglob | `pattern` |
| `readline_binding.rs` | 241 | The syntax of `bind` | `repl`. rline reads inputrc through `xo/inputrc` |
| `arithmetic.rs` | 210 | The grammar of arithmetic | `arith` |
| `prompt.rs` | 204 | The escapes of `PS1` | `repl` |
| `error.rs`, `source.rs`, `lib.rs` | 273 | Errors and positions | `syntax` |
| `snapshot_tests.rs` | 124 | Snapshot tests | `syntax`, as tests |
| `test_command.rs` | 105 | The expressions of `test` and `[[ ]]` | `syntax` |

### brush-core

| Module | Lines | Holds | hail |
| --- | --- | --- | --- |
| `interp.rs`, `shell.rs`, `shell/` | 5,313 | The interpreter and the state of the shell | `interp` |
| `commands.rs`, `callstack.rs`, `functions.rs` | 1,923 | Running commands and functions | `interp` |
| `variables.rs`, `env.rs`, `wellknownvars.rs` | 2,489 | Variables and the environment | `interp` |
| `options.rs`, `namedoptions.rs` | 1,273 | `set -o` and `shopt` | `interp` |
| `openfiles.rs`, `ioutils.rs` | 526 | The table of open files | `interp` (D7) |
| `traps.rs`, `results.rs`, `error.rs` | 1,029 | Traps, results and errors | `interp` |
| `expansion.rs`, `expansion/` | 2,979 | Word expansion and field splitting | `expand` |
| `braceexpansion.rs`, `escape.rs` | 722 | Braces and escapes | `expand`, and the escapes of `$'...'` in `syntax` (W29) |
| `arithmetic.rs`, `int_utils.rs` | 490 | Arithmetic | `arith` |
| `patterns.rs`, `regex.rs` | 1,373 | Matching and `=~` | `pattern`, `glob` |
| `extendedtests.rs` | 625 | Running `[[ ]]` | `interp` |
| `jobs.rs`, `processes.rs`, `terminal.rs`, `timing.rs` | 973 | Jobs, processes, the terminal, `time` | `proc` |
| `pathsearch.rs`, `pathcache.rs` | 294 | `PATH` and `hash` | `proc` |
| `sys/` | 3,575 | The platform layer, with stubs for other platforms | `proc` and `vfs`. hail has no tokio |
| `completion.rs`, `completion/` | 2,148 | Programmable completion | `repl` |
| `history.rs` | 1,185 | History, `HISTFILE` and `fc` | `repl` |
| `prompt.rs` | 280 | Expanding `PS1` | `repl` |
| `interfaces/` | 425 | Key bindings | `repl` |
| `builtins.rs`, `builtins/` | 820 | The registry of builtins | `builtins` |
| The rest | 515 | `extensions.rs`, `sourceinfo.rs`, `keywords.rs`, `tasks.rs`, `tests.rs`, `sys.rs`, `lib.rs` and tracing | Where each is used |

### brush-interactive

| Module | Lines | Holds | hail |
| --- | --- | --- | --- |
| `vt/`, `reedline/`, `minimal/` | 6,946 | Three line editors | Not ported. rline replaces them |
| `highlighting.rs`, `styles.rs` | 671 | Highlighting | `repl`, through transit |
| `completeness.rs` | 186 | Whether the input is complete | `repl`, through the answer of the parser (D5) |
| `interactive_shell.rs`, `completion.rs` | 620 | The interactive loop | `repl` |
| `term_detection.rs`, `term_integration.rs` | 712 | The terminal emulator and its marks | `repl`. Port what rline does not give |
| `zsh_hooks.rs` | 350 | `precmd` and `preexec`, as bash-preexec gives them | Left out (D37) |
| The rest | 175 | `input_backend.rs`, `options.rs`, `error.rs`, `refs.rs`, `lib.rs` and tracing | `repl` |

### brush-shell

| Module | Lines | Holds | hail |
| --- | --- | --- | --- |
| `entry.rs`, `args.rs`, `productinfo.rs`, `error_formatter.rs`, `lib.rs`, `main.rs` | 1,644 | The start of the program, its arguments and its errors | `main.go`, with ox |
| `config.rs` | 441 | A TOML file of configuration, in layers | `env`, as `config.yaml` (D19) |
| `events.rs`, `brushctl.rs` | 437 | The builtin `brushctl` and its events | Left out (D37) |
| `bundled.rs` | 289 | Commands shipped inside the binary, run as a child of brush | Not ported. D6 and D24 start a copy of hail where needed |

### Other parts

- `fuzz/` holds three fuzz targets: `fuzz_parse`, `fuzz_arithmetic` and
  `fuzz_highlight`. W4 ports the first two as Go fuzz tests.
- `e2e/` runs popular shell tools against brush, such as bash-completion and
  starship. hail can run them later.
- `xtask`, `benchmarks`, `schemas` and `docs` are not ported.

## The tests

### The YAML cases of brush

The cases are in `brush-shell/tests/cases`:

| Folder | Files | Cases | Marked `known_failure` |
| --- | --- | --- | --- |
| `compat` | 122 | 3,658 | 870 |
| `brush` | 12 | 207 | 2 |
| All | 134 | 3,865 | 872 |

A case gives the input as `stdin` in 3,643 cases, and arguments as `args` in
437. 203 cases give `expected_stdout`, so they run without an oracle. 41 cases
set `skip`, and 34 cases need a pseudo-terminal through `pty`.

### The tests of GNU bash

The folder `tests` of the archive holds 738 files in one subfolder:

| Kind | Files |
| --- | --- |
| `run-*`, one script for each test | 88 |
| `*.tests` | 83 |
| `*.right`, the expected output | 87 |
| `*.sub`, scripts that a test sources | 451 |

brush lists 75 of the 88 `run-*` scripts as expected failures, in
`e2e/bash-tests/xfail-list.txt`.

## How brush-parser is ported

W4 ports brush-parser into the package `syntax`. These rules hold for every
file of the port.

### Files

- One Go file ports one Rust file, and says so in a comment after the package
  clause: `// This file ports src/ast.rs of brush-parser.`
- `syntax/LICENSE.brush` holds the notice of brush, which the MIT license
  asks every copy to keep.
- The files of the port are `source.go`, `ast.go`, `tokenizer.go`, `word.go`,
  `testexpr.go`, `parser.go` and `errors.go`. A Rust file that is too long for
  one Go file is split by topic, such as `ast_string.go` for the methods that
  print the tree.
- `arithmetic.rs` and `pattern.rs` go to `arith` and `pattern` in W7, and
  `prompt.rs` and `readline_binding.rs` go to `repl` in W10.

### Types

| Rust | Go |
| --- | --- |
| A struct | A struct with the same fields, in the same order, named in Go style |
| An enum whose variants hold data | An interface with an unexported marker method, and one struct for each variant |
| An enum whose variants hold no data | A defined integer type, with one constant for each variant and a `String` method |
| `Option<T>` of a struct | `*T` |
| `Option<T>` of a string or a number, where `None` and the zero value differ | `*T`, or a value with a separate `bool` |
| `Box<T>` | `*T` |
| `Vec<T>` | `[]T` |
| `Arc<T>` | `T` |
| `usize` | `int` |
| `impl Display` | A `String` method that prints the same text |

A field keeps the meaning of the field of brush, so that the snapshots can
check it. The Go name can differ: `byte_offset` is `Offset`.

### Behavior

- The port behaves as brush-parser does, fault for fault. A fault that a
  test of hail finds is fixed in a change of its own, with a test, and named
  in the comment.
- The parser is a recursive descent parser written by hand (D5). Each rule of
  the PEG grammar in `parser/peg.rs` becomes a function of the same name, in
  Go style, with the rule in its comment.
- An error that brush prints keeps the text of brush, because the shell
  prints it.
- The package uses no reflection, no cgo and no module outside the standard
  library, so that it builds with TinyGo and stays small.

### Where the port departs from brush

D11 has hail follow brush. Four items of the backlog asked for a departure,
and the port names each one in the comments of its files.

- W28: bash reads one complete command, runs it, and then reads the next
  one. brush-parser reads the whole program first. `syntax.Reader` reads
  as bash does, in `reader.go`, which is not a port. It drives the
  tokenizer of brush, and asks the parser of brush, at each new line,
  whether the tokens so far make a whole command. The tokenizer has three
  fields that brush does not have. `lineAtATime` ends a new line at once,
  so that the tokenizer never reads past the line that ends a command.
  `recording` keeps the text that the tokenizer read. `alias` is the
  expander of W24. Without aliases, `ParseProgram` reads a whole program
  as brush-parser does, token for token.
- W24: bash expands an alias while it reads a command. brush-parser expands
  none, and brush expands one when it runs a simple command, in
  `tokenize_alias_body` of `brush-core/src/interp.rs`. `syntax/alias.go`,
  which is not a port, expands an alias in the tokenizer, as
  `read_token_word` and `alias_expand_token` of bash do. It keeps the last
  tokens as bash names them, and follows the rules of bash for where a word
  can be an alias. The tokenizer drops the word and reads the text of the
  alias in its place. The field `Aliases` of `ParserOptions` turns this on.
  brush has no such field. `interp` no longer expands an alias when a
  command runs.
- W25: brush-parser takes time that doubles with each "(" that it cannot
  match. An arithmetic command `((` and a subshell `(` both start with
  "(", and the parser tries one and then the other, so the rule
  `arithmetic_expression_piece` runs again and again at the same token.
  On 2026-11-28, 26 "(" took 0.93 seconds in brush-parser. The port keeps
  the result of that rule for each token, in `pieceCache` of
  `parser_peg.go`. A second call at the same token also records the
  failures that the first call recorded. So each tree and each error stays
  that of brush-parser, and 60 "(" take less than a millisecond. brush has
  no such cache. This is a fix that brush does not have.
- W29: bash reads some forms of a word that brush-parser does not read,
  and the port follows bash in each one:
  - `${!}` is the parameter `$!`. brush reads every "!" after `${` as an
    indirection. bash reads it as one only before a name, a digit, "@",
    "*", and "#" or "?" outside the POSIX mode. So `${!-x}`, `${!:-x}`
    and `${!:1}` use `$!`, `${!-}` is `$!` and not the indirection of
    `$-`, and `${!$}` is a bad substitution. The change is in
    `parameterIndirection`.
  - `${x~}` and `${x~~}` change the case of the first character, or of
    each character, that a pattern matches. bash does not document them.
    The port reads them as `ParameterExprToggleCaseFirstChar` and
    `ParameterExprToggleCasePattern`, two types that brush does not have.
  - A `${...}` that matches no form, such as `${x!}`, is a
    `WordPieceBadSubstitution`, a piece that brush does not have. brush
    reads it as text. bash reports a bad substitution when the word
    expands, and `expand` does so when it reaches the piece. Its text
    runs to the "}" that closes it, with a "}" for each "{" in it, so the
    default of `${x:-${y!}}` is `${y!}`. A `${` that no "}" closes runs
    to the end of the text, as in the body of a here-document or in a
    prompt. A `$(` or `$[` in it that does not parse still makes the word
    fail, as in brush.
  - In the value of an array, `[k]+=v` adds `v` to the element `k`.
    brush reads it as a value with no key. The port reads it with the
    field `Append` of `AssignmentArrayElement`, which brush does not
    have.
  - A here-document tag written with `$'...'` or `$"..."` ends at the
    tag with the quotes removed, and with the escapes of `$'...'`
    expanded, as in bash 5.3. So `<<$'EOF'` ends at the line `EOF`.
    brush removes the quotes and keeps the "$", and looks for the line
    `$EOF`. `UnquoteHereTag` in `tokenizer.go` reads the tag. The
    escapes of `$'...'` are in `syntax/ansic.go`, which `expand` and the
    builtin `echo` use too.

  `expand/fallback.go`, which turned the text of brush back into the
  results of bash, is gone, and `interp` no longer splits `[k]+=v`.
- On 2026-11-29, the tests of GNU bash found more places where bash reads
  a script differently from brush-parser. The port follows bash in each
  one. `brushDepartures` and `readerDepartures` in `syntax/brush_test.go`
  list the inputs of the YAML cases that they change, and
  `syntax/departure_test.go` tests each one:
  - A process substitution after the text of a word is a part of the
    word, as in `f=<(cmd)` and `a<(cmd)b`. brush ends the word before
    the "<". The tokenizer reads it as it reads `$(...)`, and the word
    gets a `WordPieceProcessSubstitution`. A process substitution that
    starts a word is still an operator and a subshell, as in brush,
    unless text touches it (see W41 below).
  - A syntax error in the value of an array, such as the "&" of
    `a=(x & y)`, is an `ErrParsingInArray`. bash reports it, drops the
    rest of the line, and goes on with the next line, with the status 1.
    `Reader` goes on in the same way.
  - The assignment of an array after the name of a command, as in
    `echo a=(1)`, is a syntax error at the "(", unless the name is
    `alias`, `declare`, `export`, `local`, `readonly`, `typeset`, `eval`
    or `let`. brush reads it after any name.
  - In `$(...)`, the ")" that ends a pattern of `case`, and the "(" that
    can start one, close and open nothing. brush ends `$(case a in a)
    ...)` at the ")" of the pattern.
  - In `$(...)`, a line of the here tag with a ")" after it, as `EOF)`,
    ends the body of the here-document. bash warns that the body ends at
    the end of the file, and `InputUnit.HereDocCuts` notes each one for
    the warning.
  - `esac` without a "(" before it ends a `case`, and is not a pattern.
  - `${#-}` and `${#?}` are the lengths of `$-` and `$?`. `${#%}`,
    `${#:}`, `${#=}`, `${#+}`, `${#/}` and a `${#...}` that changes case
    are bad substitutions.
  - In the POSIX mode, a "'" in a `${...}` in double quotes is text, as
    in `"${x+'a}"`, unless it follows an operator that takes a pattern,
    such as "#".
  - Where an assignment can come, `Reader` reads the subscript of an array
    element as one piece of the word, as in `a[1 + 1]=x` and
    `c[(1)]=x`. The parse of the whole program has no expander of
    aliases, which knows where a command starts, and reads it as brush
    does.
- On 2026-11-29, the tests of bash for expansion found more places where
  bash reads a word differently from brush-parser. The port follows bash
  in each one. `brushDepartures` and `TestDeparturesFromBrush` in
  `syntax/brush_test.go` list them, and `syntax/departure_test.go` tests
  each one:
  - A tilde prefix ends at the next "/" or ":", or at the end of the word.
    brush ends it at ";" and "}" too, so that `~;x` and `~}` expand.
  - In double quotes, the backslash of `\"` in `` `...` `` is removed, as
    in `` "`echo \"q\"`" ``. It stays in a here-document, and in the word
    of a `${...}` in double quotes, when no double quotes of their own are
    around the backquotes.
  - `${!name[@]}` and `${!name[*]}` list the keys only when the "}" comes
    next. Otherwise "!" is an indirection, as in `${!name[@]@Q}`. brush
    makes that a bad substitution.
  - A "/" that starts the pattern of `${x//pattern/text}` is a part of the
    pattern. So the pattern of `${x///a/}` is `/a`. brush reads an empty
    pattern there.
  - A ":" that ends a "?" of the conditional operator does not end the
    offset or the length of `${x:offset:length}`. So the offset of
    `${x:j?1:0:j}` is `j?1:0`.
  - For brace expansion, a `${...}` runs to the "}" that matches its "{",
    with each "{" and "}" in it counted. So `x{a,${u:-{1..2}}}y` has the
    two members `a` and `${u:-{1..2}}`.
- On 2026-11-29, D34 had hail follow bash where it differs from brush,
  and the port added these departures. `brushDepartures`,
  `readerDepartures` and `TestDeparturesFromBrush` in
  `syntax/brush_test.go` list them, and `syntax/departure_test.go` tests
  each one:
  - W42: `${ command; }` and `${| command; }` of bash 5.3 are a
    `WordPieceFunctionSubstitution`, a piece that brush does not have.
    brush reads a parameter expansion, and fails. The tokenizer reads the
    command in a frame of the kind `expFunctionSubstitution`. A "}" ends
    it only where a reserved word can be, at the start of a word, and a
    group command `{ ...; }` in it needs its own "}". An unclosed one is
    an `ErrUnterminatedFunctionSubstitution`.
  - W41: a process substitution that starts a word, with text that
    touches it, is one word with that text, as in `<(a)b`, `<(a)<(b)` and
    `<(a)"q"`, and an element in the value of an array, as in
    `a=(<(a))`. `procSubstWord` in `parser_simple.go` joins the tokens
    of brush into one word, from the text of the input. A process
    substitution that is a whole word stays as brush reads it.
  - `select` is a `CompoundCommandSelectClause`, which holds a
    `ForClauseCommand`. brush has no select.
  - An `in` with no words, as in `for x in; do ...; done`, is a list of
    no words. brush reads no list, and the loop runs over the positional
    parameters.
  - `Reader` parses the command of `$(...)` and `${ ...; }` when it reads
    it, as bash does, and a syntax error in it is an `ErrSubstSyntax`.
    The field `checkSubst` of the tokenizer turns this on. brush finds
    the error when the command runs.
  - In the POSIX mode, the tokenizer expands the aliases of the command of
    `$(...)` and `${ ...; }` as it reads it, as bash does. The text of
    the word holds the texts of the aliases. brush expands no alias.
  - The pattern after the `==`, `=` or `!=` of `[[ ]]` is read with
    extended globs, even when shopt extglob is off.
  - In `$(...)`, the word after the "|" or the "(" of a pattern of `case`
    is a pattern, even `esac`.
  - The two "(" of an arithmetic `for` must touch, as `((` does in bash.
    A reserved word is no assignment and starts no array, so that a
    syntax error at a reserved word, as in `echo a; fi` or `for (){`, is
    found at that word, as bash finds it. brush finds it at the token
    after it, or at the end of the input.
  - With extquote, the parser replaces each `$'...'` in a `${...}` by its
    text, as bash does as it reads the word. The text is in single quotes
    in the pattern of `#`, `%`, `/`, `^` and `,`, and outside double
    quotes. It is bare elsewhere in double quotes. So `"${$'x1'%$'t'}"`
    is `${x1%'t'}`. In the body of a here-document, only the pattern
    changes. `extquote` and `extquoteHereDoc` in `syntax/extquote.go` do
    this, and `syntax/extquote_test.go` tests it. brush reads `$'x1'` as
    a bad name.
  - After a name that takes arrays, as `declare`, the tokenizer of
    `Reader` reads the key of an element in the value of an array blanks
    and all, as in `declare -A w=([foo bar]=1)`. It already did where an
    assignment can come.
  - The key of an element of an array ends where a subscript ends, as
    `SubscriptEnd` finds it: quotes and a backslash hide a "]", and a "["
    inside opens one more level, as in `[\]]=x`. brush ends the key at the
    first "]".
  - A word that touches the ")" of the assignment of an array makes one
    word with it, as in `a=(4*3)/2`. The value is then not in
    parentheses, and the assignment is one of a scalar.
    `joinedArrayWord` in `parser_simple.go` joins the tokens.
- On 2026-11-29, the tests of bash for the printing of commands and the
  messages of the shell added these departures. The records of
  `syntax/brush_test.go` still match brush, because each new error gives
  the text of brush from its method `Error`:
  - `syntax/ast_string_bash.go` ports `print_cmd.c` of bash. `declare -f`,
    `type`, an exported function and `--pretty-print` print with it. It
    reads each `$(...)`, process substitution and `${ ...; }` of a word
    again and prints it, as `parse_comsub` of bash does, and puts each
    `$'...'` in single quotes. `ast_string.go` still prints the text of
    brush.
  - `ArithmeticCommand` and `ArithmeticForClauseCommand` have the field
    `Text`, the text between `((` and `))` with its spaces, which bash
    prints.
  - The header of an arithmetic `for` that does not hold three
    expressions is an `ErrArithForExpressions`, with the message of bash.
  - A syntax error in `[[ ]]` is an `ErrCondSyntax`. `parser_cond.go`
    reads the tokens again as `cond_term` of bash does, for its message
    and for the token that bash names.
  - A `for` loop and a `select` command take a brace group as the body,
    after the separator, as bash does. So does an arithmetic `for`.
  - With `<<-`, a tag that starts with tabs ends the body only at a line
    with the same tabs, as bash compares a line before it removes the
    tabs.
- On 2026-11-29, the tests of bash for jobs and descriptors found two more
  places where bash reads a script differently from brush-parser. The port
  follows bash in each one. `TestDeparturesFromBrush` in
  `syntax/brush_test.go` shows each, and `syntax/fdvar_test.go` tests each:
  - A name in braces that touches a redirection operator, as `{fd}>file`,
    `{fd[1]}<&0`, `{fd}<<EOF` and `{fd}<<<word`, names the variable of a
    new descriptor. The field `FdVar` of `IoRedirectFile`,
    `IoRedirectHereDocument` and `IoRedirectHereString` holds the name.
    brush has no such field, and reads `{fd}` as a word.
  - `time` and `!` come in any order and number before a pipeline, as in
    `! time cmd` and `time time -p cmd`, and `--` after `time` or
    `time -p` gives the format of POSIX. brush reads `time` only first,
    and reads `time` after `!` and `--` after `time` as commands.
- On 2026-11-30, the spec tests of Oils found more places where bash reads
  a script differently from brush-parser. The port follows bash in each
  one, and `interp/oils_compat_test.go` tests each:
  - A reserved word after an assignment or a redirection is the name of a
    command, as in `FOO=bar for` and `a=1 }`. brush reports a syntax
    error.
  - The "(" of the value of an array must touch the "=". In `a= (1)`, the
    "(" is a syntax error. brush reads an array.
  - `${###}` and `${##2}` remove a pattern from `$#`. The length form
    `${#x}` needs the "}" right after the parameter. brush reads the
    length of `$#`, and fails.
  - A "[" in the subscript of an assignment needs a "]" of its own, as in
    `a[ i[1] ]=1`.
  - The regular expression after `=~` is one word. A blank outside
    parentheses ends it, and the text in parentheses keeps its blanks. So
    `[[ a =~ c a ]]` is a syntax error, and `(a  b)` keeps two blanks.
    brush takes every token up to `]]`, with one space between two.
  - `${x:}` is a bad substitution. brush reads the offset 0.
  - A "#" in `((...))`, `$((...))` or `$[...]` starts no comment.
  - In a member of a brace expression, the "}" that matches a "{" that
    starts no brace expression is text, as in `{a,{b}}`.
- `interp/time.go` follows TIMEFORMAT, as bash does. brush prints a fixed
  format.

### Tests

- Each test of brush-parser becomes a Go test of the same name, in Go style.
- A test that compares with a snapshot calls `matchSnapshot`, in
  `syntax/ron_test.go`. Each type that a snapshot holds gets a method `ron`, in
  a test file, that writes it with the type `ron` of that file.
- The snapshots are in `syntax/testdata/brush/snapshots`, copied without
  change. A test never edits one.
- The tests pass under `go test ./syntax` and under `tinygo test ./syntax`.
- `syntax/brush_test.go` compares the port with brush-parser itself, through
  the Rust program `internal/brushref`, on every script of the YAML cases of
  brush. CONTRIBUTING.md says how to run it. A script gives the same tokens
  and the same tree, with every location, the same text when the tree is
  printed, and the same errors. A word gives the same pieces. The map
  `brushDepartures` names each input where the port departs from brush on
  purpose (W29), and the test checks that each of these still differs. On
  2026-11-28, 3,591 of the 3,592 scripts gave the same tokens and 3,590 the
  same tree, and 8,858 of the 8,871 words in them gave the same pieces. The
  other 1, 2 and 13 are the departures. brush-parser 0.5.0 on crates.io has
  the same source as the pinned tag.
- `TestDeparturesFromBrush` in the same file shows what brush-parser and
  the port give for an example of each departure of W29.
  `TestParensMatchBrush` compares every text of up to 6 characters made of
  "(", ")", a space, "x", ";" and a new line, and runs of "(" up to 14
  deep, so that the cache of W25 is checked against a parser without one.
  On 2026-11-28, all 56,154 texts matched.
- `TestReaderMatchesBrush` in the same file reads each of those scripts
  with `syntax.Reader`, one complete command at a time, and checks that it
  gives the commands of the parse of the whole program. On 2026-11-28, all
  3,592 scripts matched.
- `syntax/fuzz_test.go` holds five fuzz tests: `FuzzParse`, `FuzzRead`,
  `FuzzTokenize`, `FuzzParseWord` and `FuzzParseTestCommand`. Each input
  must not panic and must not hang, and `CheckInput` must agree with the
  parser. TinyGo does not run a fuzz test, so only Go runs them.
