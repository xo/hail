# hail

hail is a modern bash shell in pure Go, with syntax highlighting, completion,
history and job control. One static binary, for Linux, macOS, Windows, FreeBSD,
NetBSD, OpenBSD and WebAssembly. Includes coreutils, sed, awk, Perl, Python,
tmux, ssh, sshd and other utilities.

<p align="center">
  <img src="docs/demos/demo.gif" alt="hail colors a for loop and a pipeline in the style onedark as they are typed, runs them, and completes a command, a variable and a file name with Tab" width="80%"/>
</p>

<div align="center">
  <a href="https://hail.xoxo.sh" title="Documentation">Documentation</a> |
  <a href="https://hail.xoxo.sh/start/try/" title="Try it in your browser">Try it</a> |
  <a href="#installing" title="Installing">Installing</a> |
  <a href="#features" title="Features">Features</a> |
  <a href="#applets" title="Applets">Applets</a> |
  <a href="#contributing" title="Contributing">Contributing</a> |
  <a href="#license" title="License">License</a>
</div>

<br/>

[![Unit Tests][hail-ci-status]][hail-ci]
[![Go Reference][goref-hail-status]][goref-hail]
[![Releases][release-status]][releases]
[![Discord Discussion][discord-status]][discord]

[hail-ci]: https://github.com/xo/hail/actions/workflows/test.yml "Test CI"
[hail-ci-status]: https://github.com/xo/hail/actions/workflows/test.yml/badge.svg "Test CI"
[goref-hail]: https://pkg.go.dev/github.com/xo/hail "Go Reference"
[goref-hail-status]: https://pkg.go.dev/badge/github.com/xo/hail.svg "Go Reference"
[release-status]: https://img.shields.io/github/v/release/xo/hail?display_name=tag "Latest Release"
[releases]: https://github.com/xo/hail/releases "Releases"
[discord]: https://discord.gg/WDWAgXwJqN "Discord Discussion"
[discord-status]: https://img.shields.io/discord/829150509658013727.svg?label=Discord&logo=Discord&colorB=7289da&style=flat-square "Discord Discussion"

## Installing

On macOS and Linux, install hail with Homebrew:

```bash
brew install xo/xo/hail
```

With Go 1.27.4 or later, build it from source. The first build compiles Perl and
Python, and needs about 5 GB of memory:

```bash
CGO_ENABLED=0 go install github.com/xo/hail@latest
```

[Install hail](https://hail.xoxo.sh/start/install/) has the packages for Debian,
Ubuntu, Fedora and RHEL. The [Releases][releases] page has a build for each
system.

## Features

- **bash 5.3**: hail runs bash scripts with the output, the errors and the exit
  status of GNU bash 5.3. On 84 of the 86 test files of GNU bash, it gives the
  answers of bash ([compatibility](https://hail.xoxo.sh/project/compatibility/)).
- **A shell for the terminal**: colors as you type in 168 styles, Tab completion
  that works with bash-completion, history search, emacs and vi keys, your
  inputrc, and job control
  ([guide](https://hail.xoxo.sh/guides/interactive-shell/)).
- **One binary**: hail uses no cgo and no C library. It runs natively on Windows,
  without MSYS or Cygwin.
- **More than 280 commands inside**: a script can use `ls`, `grep`, `tar`, `curl`,
  `jq` or `python3` on a machine that has none of them.
- **Jump to a directory**: `z foo` goes to the directory that matches `foo` and
  that you use most. It works as z.sh does, and is off by default
  ([guide](https://hail.xoxo.sh/guides/z/)).
- **One configuration file**: `config.yaml` sets the prompt, aliases, colors and
  keys of the interactive shell. A script does not read it, so it behaves the same
  on every machine
  ([configuration](https://hail.xoxo.sh/guides/configuration/)).

```bash
hail                         # an interactive shell
hail script.sh arg1 arg2     # run a script
hail -c 'echo "$1"' hail hi  # run a command
```

Started under the name `bash`, `sh` or `rbash`, hail acts as that shell and reads
its startup files ([guide](https://hail.xoxo.sh/guides/bash-sh-rbash/)).

## Applets

An applet is a command that hail holds in its own binary. hail runs it when `PATH`
has no program of its name:

| Kind | Some of the applets |
| --- | --- |
| Files and text | the commands of coreutils, `find`, `grep`, `sed`, `awk`, `diff`, `patch`, `less`, `nano` |
| Languages | `perl`, `python3`, `bc`, `jq` |
| Archives | `tar`, `zip`, `7z`, `rar`, `gzip`, `xz`, `zstd` |
| Network | `ssh`, `sshd`, `scp`, `rsync`, `curl`, `wget`, `git` (the part that fetches and checks out), `dig`, `ping`, `mtr`, `nmap`, `nc` |
| System | `tmux`, `btop`, `top`, `ps`, `ss`, `lsof`, `ip`, `lsblk` |

```bash
hail -c 'python3 -c "print(6 * 7)"'             # from the shell
hail --applet=tar -czf site.tar.gz site         # one applet, without the shell
hail --manual=tmux                              # the manual of tmux
go install github.com/xo/hail/cmd/tmux@latest   # one applet as its own program
```

[hail.xoxo.sh/reference/applets](https://hail.xoxo.sh/reference/applets/) has a
page for each applet.

## Related projects

| Project | What it is to hail |
| --- | --- |
| [xo/rline][rline] | Line editing, history and completion |
| [xo/transit][transit] | Syntax highlighting, as a pure Go port of tree-sitter |
| [xo/ox][ox] | The command line and `config.yaml` |
| [reubeno/brush][brush] | The bash in Rust whose parser and tests hail ports |

## Contributing

Report a bug, ask a question, or propose a feature in
[Discussions](https://github.com/xo/hail/discussions).
[CONTRIBUTING.md](CONTRIBUTING.md) says how to build hail and run its tests, and
[docs/DESIGN.md](docs/DESIGN.md) describes its design.

## License

hail is under the [MIT license](LICENSE). The file `LICENSE` in a release also
holds the licenses of the code that hail links. The YAML test cases that come from
brush keep the MIT notice of brush. No file of GNU bash is in this
repository. The applets `rar` and `unrar` use `compress/rar` of
[xo/magic](https://github.com/xo/magic), which is under the
[Apache License 2.0](https://github.com/xo/magic/blob/v0.13.1/compress/rar/LICENSE).

[brush]: https://github.com/reubeno/brush
[ox]: https://github.com/xo/ox
[rline]: https://github.com/xo/rline
[transit]: https://github.com/xo/transit
