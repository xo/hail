# D58. hail nano is an applet with its own specification

Status: Decided. Amends D51 and D56 for this applet only.

The maintainer decided on 2026-12-09 that hail gives a small full-screen
editor that replaces GNU nano, as an applet. [EDITOR.md](../EDITOR.md) holds
the brief, the views of the models and the design. The maintainer answered
its questions on the same day. On 2026-12-10 the maintainer decided how the
applet reads `config.yaml`, and said that it is a simple editor, and not a
full replacement of GNU nano.

## The rules

- The applet is named `nano`, and its title bar and `--version` call it
  hail nano. The name goes into the list `other` of the manifest. hail runs
  it only when the search of `PATH` finds a link to hail, so a GNU nano
  that comes first on `PATH` still runs.
- It has no reference program. D51 compares every other applet with the
  golden answers of its reference. hail nano follows the keys and the
  layout of the screen of GNU nano, and EDITOR.md is its specification. Its
  tests check that specification on a model of the terminal.
- It saves a file in place, as GNU nano does. It opens the named file
  without truncating it, writes, truncates to the new length, syncs and
  closes, and checks each step. The file keeps its inode, its mode, its
  owner and its hard links. It warns when another program changed the file
  after the editor read it.
- When the terminal hangs up, or a signal ends it, with changes that are
  not saved, it writes the text to `NAME.save` next to the named file, as
  GNU nano does. It never writes over a file that exists.
- `NAME.save` and `config.yaml` are the only files that it opens without a
  name from the user. They are an exception to D56 for this applet. It
  reads `config.yaml` and never writes it, and it does not read it in
  restricted mode.
- D56 says that an applet under its own name reads no `config.yaml`. hail
  nano reads its section under its own name too, by the decision of
  2026-12-10. The section holds only the width of a tab and four flags
  that are on or off, and the messages about the file never quote its
  values or its lines. So a `HOME` or an `XDG_CONFIG_HOME` that a user
  chose under `sudo -E` gives that user no more than the flags of the
  command line give.
- It takes the widths of characters from `github.com/mattn/go-runewidth`,
  which goes on the allowed list of `appletvet`. The module is already in
  every build of hail, through `rline`, and TinyGo builds it.
- A session of the terminal in `Host` comes before the editor. It gives a
  read with a deadline, and the events of a resize, a hang up and a resume.
  W83 comes with it, so that a read ends when the context ends and Ctrl-Z
  stops an applet. `top`, `watch`, `more` and `less` then move to the
  session too.
- In the process of the shell, it refuses a file larger than 128 MB. A
  copy of hail, which an interactive shell starts at the prompt, has no
  limit of its own.
- The first version runs on Linux, macOS, the BSDs and the console of
  Windows, where `Host` turns on the VT mode. The browser build compiles it,
  and it says there that it needs a terminal.
- It reads no nanorc file. It takes its options from the section `nano` of
  `config.yaml` of hail, and then from the command line. The maintainer
  decided on 2026-12-10 that the applet reads `config.yaml` itself, when
  the file is there, at the path where hail finds it (D19). It takes the
  variables that find the path from the environment of its invocation, and
  reads the file through `inv.FS`, so D49 holds. No variable of the
  environment and no field of the invocation carries the section. A file
  that is not there, or that has no section `nano`, changes nothing.
  `appletvet` lets an applet call `PathFrom` and `Section` of the package
  `env`, and no other function of it.
- The maintainer said on 2026-12-10 that hail nano is a simple editor, and
  not a full replacement of GNU nano. It does not grow past the first
  version of EDITOR.md.

## Why

A system of hail alone has no editor, because `vi` and `ed` are out with
the interpreters. A user of nano expects the name `nano` and its keys. The
screen of GNU nano is not a target that hail can match byte for byte, so
the specification replaces the reference. The save in place keeps the
links and the owner of a file, as GNU nano does. The save on a hang up
keeps the work of a user whose connection drops, and a user of nano
expects to find it.
