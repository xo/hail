# A small editor in the manner of nano

This document holds the brief for hail nano, a small full-screen text
editor that hail gives as the applet `nano`, and its design,
which weighs the views of two models. The maintainer answered the
questions of the design on 2026-12-09, and D58 records the answers.

## Why

The maintainer asked on 2026-12-09 for a small editor in the manner of GNU
nano, written in pure Go, as an applet of hail. A system that holds only
hail has no editor today: `vi` and `ed` are in the tier Out of
[APPLETS.md](APPLETS.md), with the interpreters.

## What it is

The editor is a full-screen editor of text files with the keys of nano. It
is not a port of nano. It holds no code and no text of nano, which is under
the GPL 3. The keys and the layout of the screen follow nano, so that a user
of nano can work in it without learning new keys.

The maintainer said on 2026-12-10 that hail nano is a simple editor, and
not a full replacement of GNU nano. It stays at the features of the first
version below, and does not add the other features of GNU nano.

D51 compares an applet with its reference program, and the tests of an
applet compare its answers with the golden answers of that program. An
editor has no output but its screen, and the screen of nano is not a
target that hail can match byte for byte. So the editor has no reference
program. This document is its specification, and its tests check the
specification.

## What the first version does

1. It opens one file named on the command line, or an empty buffer, and
   `+LINE,COLUMN` moves the cursor before the first screen.
2. It shows a title bar, the text, a status line and two lines of help
   keys, as nano does.
3. It moves with the arrows, Home, End, Page Up, Page Down, `^A`, `^E`,
   `^Y`, `^V`, `M-\` and `M-/`. `^_` goes to a line and a column.
4. It inserts and deletes text, and joins and splits lines.
5. `^K` cuts the line or the marked region, `^U` pastes, and `M-6` copies.
   `^^` (or `M-A`) sets the mark.
6. `^W` searches forward, `M-W` repeats, and `^\` replaces. A search can
   use the regular expressions of hail (W93).
7. `M-U` undoes and `M-E` redoes.
8. `^O` writes the file, `^X` leaves and asks to save a changed buffer, and
   `^R` inserts another file.
9. `^G` shows a help screen with its own text, and `^C` shows the position.
10. It reads and writes UTF-8. It shows wide and combining characters in
    their columns, and it keeps a byte that is not UTF-8 as it is.
11. It keeps the line ends of the file: Unix, DOS or old Mac. It keeps a
    file without a newline at its end in that state, unless an option asks
    for a newline.
12. It shows tabs at a width of 8, which an option changes.
13. It follows a resize of the window, and Ctrl-Z suspends it where the
    terminal allows.
14. `--help` comes from ox, as for every applet. `-v` opens a file to read
    only, and `-R` is the restricted mode of nano.

## What the first version leaves out

Syntax colors and nanorc files, several buffers, the file browser, spell
checks, justify, the mouse, macros, a linter or a formatter, and soft
wrapping. `^T`, which runs a command in nano, is out, by D56: an applet
gives a user no more than the GNU program and bash give, and an editor that
runs a program gives a confined shell a way out.

## The rules of hail that bind it

1. hail is pure Go, with no cgo. It builds with Go on every system and with
   TinyGo on Linux and WebAssembly. Under TinyGo each goroutine is a thread
   with a stack of 8 MB.
2. An applet is a package under `applets/` with the interface of D49. It
   gets an `applet.Invocation`: its arguments, the standard input, output
   and error, the file system `inv.FS` of D23, the working directory, the
   environment and the umask. It reaches the system only through
   `inv.Host`: the clock, the users, and `Terms`, which gives the settings
   and the size of a terminal. It never calls a file function of the `os`
   package (rule 12 of AGENTS.md).
3. `internal/cmd/appletvet` checks every applet (W81). An applet starts a
   goroutine only through `applet.Go`, writes no variable of a package after
   its `init`, does not import `time` or `os`, and imports only the packages
   of an allowed list. `golang.org/x/text`, `go-runewidth` and `xo/rline`
   are not on that list today. `xo/terminfo` and the package `regex` of hail
   are.
4. `Host.Clock` has no timer today, and the applet gets no signal of a
   resize. `top` and `watch` draw the screen, but they do not follow a
   resize.
5. A read of an applet does not end when the context of the applet ends,
   and Ctrl-Z does not stop an applet in the process of the shell. W83 will
   give both. An interactive shell turns on `shopt applet_process`, so an
   applet that the user starts at the prompt runs as a copy of hail, a
   process of its own. A script runs an applet in the process of the shell.
6. An applet shares the heap of the shell when it runs in its process. A
   large file must not fill the memory of the shell.
7. D56: an applet runs no program and opens no file that the user did not
   name. A shell of root runs every applet as a copy of hail.
8. D55: every applet has a fuzz target.
9. `more` (W126) and `less` (W127) are being written now. They read keys
   from the terminal and draw the screen, so the editor can share their
   parts.

## The questions for the design

1. How does the editor hold the text: a slice of lines, a gap buffer, a
   piece table or a rope? Weigh the undo, a large file, the memory of the
   shell and TinyGo.
2. How does it draw the screen: a full redraw, or a model of the screen
   with a diff? Which escape sequences does it assume, and when does it use
   terminfo through `xo/terminfo`?
3. How does it decode the keys: the sequences of the arrows and the keys
   with Alt, bracketed paste, and the time out after a lone Escape without
   a timer in `Host.Clock`?
4. How does the loop of events run under the rules of `appletvet`: one
   goroutine that reads the keys, or none? How does it learn of a resize
   without a signal?
5. How does it save a file: in place, as nano does, or through a temporary
   file and a rename? What happens to the mode, the owner, a hard link and
   a symbolic link? What does it save when the terminal hangs up?
6. What is its name: `nano`, which a user of nano expects to find, or a
   name of its own, as BusyBox and toybox give their own programs?
7. Which parts of hail must change first, such as `Host`, the allowed
   imports, or W83, and in which order?
8. How is it tested: a model of the terminal that a test reads as a grid of
   cells, cases of keys and screens, the fuzz target, and the runs under
   TinyGo?
9. How large is it in lines of Go and in bytes of the binary, in which
   steps is it built, and what are the risks?

## The views of the models

The brief went to three models on 2026-12-09: GPT-6 Astra, Gemini 3.1 Pro
and DeepSeek V4 Pro. DeepSeek did not answer. The two answers agree on most
points. Where they differ, the design below says which view it takes and
why.

| Question | GPT-6 Astra | Gemini 3.1 Pro |
| --- | --- | --- |
| Text | A piece table in 32 KB chunks, indexed by a balanced tree, under a memory budget of 64 MB | A piece table with one slice of pieces, and an index of the newlines |
| Screen | A grid of cells and a diff. Terminfo once at the start | A grid of cells and a diff. A fixed set of ANSI sequences, and terminfo only for rare keys |
| Keys | A decoder of sequences, and Escape alone after 40 ms, through a read with a deadline that `Host` gives | The same decoder, and `Terms.Poll(timeout)` in `Host` |
| Loop | One loop and no goroutine. A session of the terminal in `Host` gives the keys, a resize, a hang up and a resume as events | One loop and no goroutine. It reads the size after each key, and later `Host` puts a resize into the input |
| Save | In place, as nano does. A temporary file is a file that the user did not name (D56) | A temporary file and a rename, and in place for a file with hard links |
| Hang up | No file of recovery, by D56 | `NAME.save`, as nano writes |
| Name | `nano`, with "hail nano" in its title and its version | `nano` |
| Widths | Generated tables of Unicode, shared with the pagers | Add `go-runewidth` to the allowed imports |
| Size | 8,000 to 12,000 lines and 5,000 to 8,000 lines of tests, 0.6 to 1.5 MB | 2,200 lines, 120 to 150 KB |

Two claims of the models were checked against the code. `go-runewidth`
is already in every build of hail, through `rline`, and TinyGo builds it,
so the fear of Gemini that TinyGo cannot build it does not hold. GPT-6
Astra says that D56 forbids the read of terminfo files. `clear` and `reset`
already read terminfo through `xo/terminfo`, so the editor can do the same.

## The design

### The text

The editor holds the text in a piece table. The file that it read stays in
one buffer that does not change. Each insert goes to the end of a second
buffer. The text is a slice of pieces, and each piece names a span of one
of the two buffers and counts the newlines in it. An undo restores the
pieces of a change, and copies no text. The bytes of the file stay as they
are: a byte that is not UTF-8, and the end of each line, Unix, DOS or old
Mac, even when the file mixes them.

A slice of pieces is enough for the files of an editor of this size. A
balanced tree, as GPT-6 Astra proposes, can replace it later behind the
same type, when a measure shows the need.

In the process of the shell, the editor refuses a file larger than 128 MB,
and the undo drops its oldest changes when it passes its part of that
budget (D58). The budget matters in a script, where the editor runs in the
process of the shell. A user at the prompt runs it as a copy of hail,
which has no limit of its own.

### The screen

The editor draws into a grid of cells, compares it with the grid of the
last frame, and writes only the cells that changed. A cell holds a
cluster of characters, its width (0 for the second half of a wide
character, 1 or 2), and its attributes. A resize, a resume and Ctrl-L
redraw the whole screen. The editor uses the alternate screen, the moves of
the cursor, the erase to the end of the line, reverse video and the cursor
on and off. It takes these from terminfo through `xo/terminfo`, as `clear`
does, with a fixed set of VT100 sequences when terminfo has no entry. It
moves sideways on a long line, as nano does without soft wrapping.

### The keys

A decoder turns the bytes of the terminal into keys: text in UTF-8, the
control keys, the sequences of the arrows and the function keys, and Alt
as Escape and a key. It reads bracketed paste as text, and makes one paste
one change for the undo. Escape alone becomes a key when no byte follows in
40 ms. That needs a read with a deadline, which hail does not give today.

### The loop

The editor runs one loop and starts no goroutine. Each turn waits for the
next event from the terminal: bytes, a resize, a hang up or a resume. This
needs a session of the terminal in `Host`, as GPT-6 Astra proposes. It is
the largest change to hail, and `top`, `watch`, `more` and `less` need it
too: none of them follows a resize today. The session comes before the
editor (D58). On Windows, the session turns on the VT mode of the console.
In the browser build, the editor says that it needs a terminal.

### The save

The editor writes a file in place, as nano does. It opens the named file
without truncating it, writes from the start, truncates to the new length,
syncs and closes, and checks the error of each step. The file keeps its
inode, its mode, its owner and its hard links, and the save follows a
symbolic link to its target. Before it writes, the editor compares the size
and the time of change with those that it read, and asks when another
program changed the file. A save that a full disk or a crash cuts off can
leave the file broken. A save through a temporary file and a rename avoids
that, but loses hard links and makes a file that the user did not name.

When the terminal hangs up, or a signal ends the editor, with changes that
are not saved, it writes the text to `NAME.save` next to the named file,
and never over a file that exists. D58 allows this one file as an
exception to D56.

### The options

The editor reads no nanorc file. It takes its options from `config.yaml`
of hail and from the command line (D58).

The command line takes these flags. Each flag has the name that GNU nano
gives it, where GNU nano has the flag:

| Flag | Key of `config.yaml` | What it does |
| --- | --- | --- |
| `-T N`, `--tabsize=N` | `tabsize` | Shows a tab at a width of N columns. The default is 8. |
| `-E`, `--tabstospaces` | `tabstospaces` | Types spaces in place of a tab. |
| `--finalnewline` | `finalnewline` | Adds a newline to the end of a file that has none, when the editor saves it. |
| `-L`, `--nonewlines` | none | Keeps a file without a newline at its end. This is the default. |
| `-x`, `--nohelp` | `nohelp` | Hides the two lines of help keys. |
| `-c`, `--constantshow` | `constantshow` | Shows the position of the cursor on the status line at all times. |
| `-v`, `--view` | none | Opens the file to read only. |
| `-R`, `--restricted` | none | The restricted mode of GNU nano. |

GNU nano adds the newline by default, and `-L` turns that off. hail nano
keeps the bytes of a file by default, so `--finalnewline` is its own flag.
It takes `-L` so that a command line written for GNU nano still works. `-v`
and `-R` hold for one run, so the section has no key for them.

In restricted mode, the editor reads and writes only the file on the
command line. `^R` does nothing, `^O` cannot save under another name, and
Ctrl-Z does not suspend the editor.

The section of `config.yaml` is named `nano`. The key `editor` already
holds the options of the line editor of the shell (D27), so the section
takes the name of the applet. Each key gives one flag. The flags of the
section come before the command line, so the command line wins over a
number. A key that is true turns its flag on, and a key that is false
leaves the default. The command line cannot turn off a flag that the
section turned on.

```yaml
nano:
  tabsize: 4
  tabstospaces: true
  finalnewline: true
```

The maintainer decided on 2026-12-10 that the applet reads `config.yaml`
itself, when the file is there (D58). It finds the file at the path where
hail finds it: `hail/config.yaml` under the configuration directory of the
user, by the rules of `os.UserConfigDir` (D19). It takes the variables of
those rules, such as `XDG_CONFIG_HOME` and `HOME`, from the environment of
its invocation, and reads the file through `inv.FS`. The function
`PathFrom` of the package `env` gives the path, and `Section` decodes the
YAML with the decoder of the shell. No variable of the environment and no
field of the invocation carries the section, and the shell copies nothing
to the applet. The applet reads the file in each of the ways that it runs:
in the process of the shell, as a copy of hail, and as the standalone
binary of `applets/cmd/nano`.

When the file is not there, or has no section `nano`, nothing changes. A
file that the editor cannot read or decode, and a key with a value that is
not valid, give a message on the standard error, and the editor starts
without them, as the shell does. A key that the editor does not know is
ignored, as the shell ignores it. `-R` reads no file but the file on the
command line, so the editor reads `config.yaml` only after it read its
command line, and not in restricted mode. `--help` and `--version` read no
file.

### The name

The applet is named `nano`, and its title bar and `--version` call it hail
nano (D58). A user types `nano`, and a system of hail alone then has an
editor under that name, which nobody takes for GNU nano. hail runs the applet only when the search of `PATH` finds a link
to hail, so a GNU nano that comes first on `PATH` still runs. The name goes
into the list `other` of the manifest, as `file` did.

### The changes to hail, in order

1. W83: a read of an applet ends when its context ends, and Ctrl-Z stops
   an applet in the process of the shell.
2. A session of the terminal in `Host`: a read with a deadline, and the
   events of a resize, a hang up and a resume. A test gives a session that
   it drives.
3. `go-runewidth` on the allowed list of `appletvet` (D58).
4. A match of `regex` that a budget of steps or a context can stop, so
   that a search in a large file cannot hang the editor.
5. The parts of the terminal that `more` and `less` share with the editor,
   in a package under `applets/internal`, when both pagers are in.

### The tests

The tests check the specification. A model of the terminal reads the
output of the editor into a grid of cells, and each case gives keys and the
screen that must follow, with the cursor and the attributes. hail already
has such a model for its tests of the terminal. Other tests compare the
piece table with a plain slice of bytes after random edits and undos, and
check the files that do not end with a newline, the mixed line ends, the
bytes that are not UTF-8, the long lines and the wide characters. Other
cases make each step of a save fail. The fuzz targets of D55 cover the
decoder of keys, the piece table and the search. Every test runs under Go
and TinyGo.

### The size and the steps

The two models differ by a factor of four. The estimate of this design is
4,000 to 6,000 lines of Go for the editor, as many lines of tests, and the
changes to hail above. It adds a few hundred KB to a build of hail that
already has the pagers. A measure replaces this estimate once the editor
builds, as W88 measures the other applets.

1. The changes to hail of steps 1 to 4 above.
2. The piece table, the undo and their tests.
3. The screen, the keys and the moves, with the screen tests.
4. Editing, the mark, cut, copy and paste, and the undo of each.
5. The search and the replace, and the prompts.
6. The save, `^R`, the help, `-v` and `-R`.
7. The fuzz targets, the measures of size, and the runs under TinyGo.

### The risks

1. The terminal: a read that does not end, a stop that leaves the terminal
   in raw mode, or a hang up that loses the edits.
2. The save in place: a full disk or a crash in the middle of a save
   breaks the file, and another program can change it at the same time.
3. Input that a user did not expect: a huge line, a regular expression that
   takes very long, a width that the terminal draws in another way than the
   table says.

## The answers of the maintainer

The maintainer answered on 2026-12-09, and D58 records each answer:

1. The applet is named `nano`, and it calls itself hail nano. It is meant
   to replace GNU nano.
2. A save writes in place, as GNU nano does.
3. A hang up with unsaved changes writes `NAME.save`, as an exception to
   D56.
4. `go-runewidth` goes on the allowed imports.
5. The session of the terminal in `Host`, with W83, comes before the
   editor.
6. In the process of the shell, the editor refuses a file larger than
   128 MB.
7. The first version runs on Linux, macOS, the BSDs and the console of
   Windows.
8. The editor reads no nanorc file, and takes its options from
   `config.yaml`.

The maintainer answered again on 2026-12-10, and D58 records each answer:

1. The applet reads `config.yaml` itself when the file is there, by the
   rules with which hail finds it. No variable of the environment and no
   other setting carries its section.
2. hail nano is a simple editor, and not a full replacement of GNU nano.
