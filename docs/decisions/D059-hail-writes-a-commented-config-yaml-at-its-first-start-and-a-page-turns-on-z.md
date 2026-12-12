# D59. hail writes a commented config.yaml at its first start, and a page turns on z

Status: Decided. Amends D19.

The maintainer decided on 2026-12-12 that hail writes its configuration file
as usql writes its own. In the same request, the maintainer asked for z in
the browser build, and for an option of `shopt` named `hailz` that turns on
z. W143 holds the work.

## The rules

- An interactive hail that reads `config.yaml` makes its configuration
  directory when the directory does not exist. D19 says when hail reads the
  file. The directory is `hail` under the configuration directory of the
  user, such as `~/.config/hail`. hail writes `config.yaml` in it, with
  every key commented out and set to its default. The directory has the
  mode 0700 and the file the mode 0600, as in usql.
- hail writes nothing when the directory exists. A user who deletes the
  file does not get it back, and a user who empties the directory keeps it
  empty.
- hail does not write the directory when it runs a script, when it runs
  under the name `bash` or `sh`, or with `--norc`. Each of them reads no
  `config.yaml`.
- A shell that runs in a web page reads `config.yaml` through the files of
  the page, at the path that `$HOME` of the page gives. ox reads the file
  through an `fs.FS` that the shell gives it, with `ox.ConfigFS`, from ox
  v0.10.2.
- A page writes `/home/user/.config/hail/config.yaml` when
  `/home/user/.config/hail` does not exist. It is the file of the first
  rule, with `z: true`. A page that gives its own directory keeps it.
- The option `hailz` of `shopt` turns z on and off: the builtin, its
  completion, and the record of the working directory before each prompt.
  `z: true` in `config.yaml` turns it on. Every build takes the name. bash
  has no such option, so `shopt` with no name lists it only in a build that
  holds an applet, as it lists the options of D48. A build without an
  applet lists what bash lists.
- `enable -f FILE z` still loads the builtin without the record, as it
  loads the other builtins that hail can load.

## Why

usql writes its file in this way, and hail follows the conventions of usql.
A user who opens the file sees every key and its default. In a page, the
user has no file of their own, and the page shows what hail can do, so z
is on there.
