# hail

`hail` is a bash shell written in pure Go. It runs your bash scripts, and you
can use it as your shell at the terminal. It is one static binary with no C
library, for Linux, macOS, Windows, FreeBSD, NetBSD and OpenBSD, and it also
runs as WebAssembly.

<p align="center">
  <img src="docs/demos/demo.gif" alt="hail colors a for loop and a pipeline in the style onedark as they are typed, runs them, and completes a command, a variable and a file name with Tab" width="80%"/>
</p>

<div align="center">
  <a href="#installing" title="Installing">Installing</a> |
  <a href="#using-hail" title="Using hail">Using hail</a> |
  <a href="#configuration" title="Configuration">Configuration</a> |
  <a href="#styles" title="Styles">Styles</a> |
  <a href="#the-interactive-shell" title="The interactive shell">Interactive shell</a> |
  <a href="#windows" title="Windows">Windows</a> |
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

## What hail gives you

- hail gives the output, the errors and the exit status of GNU bash 5.3.
  On the tests of GNU bash 5.3, hail gives the answers of
  bash on 84 of 86 test files, and brush 0.5.0 on 12. On the 3,740 cases of
  brush that test what bash does, checked against the answers of bash, hail
  passes 3,730 and brush 2,862.
- hail uses no cgo and links no C library. It runs natively on Windows,
  without MSYS or Cygwin, and it builds with [TinyGo][tinygo] and for
  WebAssembly.
- One binary also holds more than 250 commands, such as `ls`, `grep`, `tar`,
  `curl`, `jq`, `ssh`, `tmux`, `python3` and `perl`. A script can use them on a
  machine that lacks them.
- The interactive shell has line editing in emacs or vi mode, your inputrc,
  history, Tab completion that works with bash-completion, colors as you
  type in any of 168 styles, and job control.
- A script behaves the same on every machine, because hail reads no bashrc.
  Your settings go in `config.yaml`, which only the interactive shell reads.

hail started as a port of [brush][brush], a bash written in Rust, and
follows bash where the two differ. It is also the full example of three
`xo` packages: [ox][ox] for the command line, [rline][rline] for line
editing, and [transit][transit] for syntax highlighting.

## Installing

Build hail from source with Go, with cgo turned off, so that the binary is
static:

```bash
git clone https://github.com/xo/hail.git
cd hail
CGO_ENABLED=0 go build .
```

On Linux, you can also build hail with TinyGo. Give TinyGo the flag
`-stack-size=8MB`, which hail needs for a deep recursion
([D28](docs/decisions/D028-a-build-of-tinygo-gives-each-goroutine-a-stack-of-8-mb.md)),
and the tag `noasm`:

```bash
tinygo build -tags noasm -stack-size=8MB .
```

A build holds every applet, which is a command that hail has inside it. The
section [Applets](#applets) says how to leave applets out. The first build
with Go compiles Python and Perl, and needs about 5 GB of memory.

Each release on the [Releases][releases] page holds builds for Linux,
macOS and Windows on amd64 and arm64, for FreeBSD, NetBSD and OpenBSD on
amd64, and the builds of TinyGo for WASI and for the browser.

On macOS and Linux, install hail with Homebrew:

```bash
brew install xo/xo/hail
```

On Debian and Ubuntu, install hail from the apt repository at
`apt.xoxo.sh`, for amd64 and arm64. The package holds the static binary of
a release, so it depends on nothing:

```bash
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSLo /etc/apt/keyrings/hail.gpg https://apt.xoxo.sh/hail.gpg
echo 'deb [signed-by=/etc/apt/keyrings/hail.gpg] https://apt.xoxo.sh stable main' \
  | sudo tee /etc/apt/sources.list.d/hail.list
sudo apt update
sudo apt install hail
```

On RHEL, Fedora and other systems that use dnf, install hail from the RPM
repository at `rpm.xoxo.sh`, for x86_64 and aarch64:

```bash
sudo curl -fsSLo /etc/yum.repos.d/hail.repo https://rpm.xoxo.sh/hail.repo
sudo dnf install hail
```

Both repositories sign with the key whose fingerprint is
`676217B50889051349CA59A528421EF60123BBBF`.

The texts of `help` in GNU bash are under the GPL, so hail gives a short
text of its own for each builtin. CONTRIBUTING.md says how to make a build
with the texts of bash
([D38](docs/decisions/D038-the-texts-of-the-help-of-gnu-bash-are-only-in-a-build-with-the-tag-gnubash.md)).

## Using hail

hail takes the command line of bash 5.3:

```bash
hail                         # an interactive shell
hail script.sh arg1 arg2     # run a script
hail -c 'echo "$1"' hail hi  # run a command
hail -n script.sh            # check a script without running it
hail --pretty-print x.sh     # print a script as bash prints it
```

`hail --help` lists the options. hail does not support `-D` and
`--dump-po-strings` yet, and ends with status 2 when it gets one of them.

To run a script with hail, put hail in its first line, or run it with
`hail script.sh`:

```bash
#!/usr/bin/env hail
```

`$BASH_VERSION` reports the release of bash that hail follows. A script that
must know that hail runs it tests `$HAIL_VERSION`.

### Using hail as bash

Started under the name `bash`, hail acts as bash. It reads the startup
files of bash in place of `config.yaml`: `/etc/profile` and the first of
`~/.bash_profile`, `~/.bash_login` and `~/.profile` for a login shell, and
`~/.bashrc` for an interactive shell that is not a login shell. A login
shell runs `~/.bash_logout` when it ends. hail does not read
`/etc/bash.bashrc`, which some systems build into their bash. To try it
from bash:

```bash
exec -a bash hail
```

A link named `bash` to hail does the same. Do not put such a link before
the real bash in `PATH`, because every script that runs `bash` then runs
hail.

Under the name `sh`, hail turns on POSIX mode, reads `/etc/profile` and
`~/.profile` for a login shell, and reads the file that `$ENV` names for an
interactive shell. Under the name `rbash`, or with `-r`, hail is a
restricted shell, as bash is. A restricted shell is not a sandbox
([D39](docs/decisions/D039-hail-has-the-restricted-shell-of-bash-and-the-name-rbash.md)).

Under its own name, hail reads no bash startup file. To try your bash
setup in hail, source it at the prompt:

```bash
source ~/.bashrc
```

## Configuration

An interactive hail reads `config.yaml` from its configuration directory. A
script that hail runs does not read it:

| Platform | Directory |
| --- | --- |
| Linux and other Unix systems | `$XDG_CONFIG_HOME/hail`, which is `~/.config/hail` by default |
| macOS | `~/Library/Application Support/hail` |
| Windows | `%AppData%\hail` |

When the directory does not exist, the first interactive hail makes it,
with a `config.yaml` in which every key is commented out and shows its
default. To change a key, remove the `#` in front of it. hail does not
write the file again, even after you delete it.

The file holds settings, and not code. Every key is optional:

```yaml
prompt: '\u@\h:\w\$ '    # PS1
prompt2: '> '             # PS2
env:                      # variables to set and export
  EDITOR: vim
set: [noclobber]          # options of set -o
shopt: [globstar]         # options of shopt
aliases:
  ll: ls -l
history:
  file: ~/.local/state/hail/history   # HISTFILE
  size: 10000                         # HISTSIZE
  file_size: 20000                    # HISTFILESIZE
  control: [ignoreboth]               # HISTCONTROL
  ignore: [ls, bg]                    # HISTIGNORE
editor:
  vi: false               # edit in vi mode, as set -o vi does
  color: true             # color the line as you type it
  style: onedark          # the style of the colors, by name or path
  styles:                 # the style of a kind of word, over the style
    keyword: 'bold #c678dd'
  bindings:               # key bindings, as lines of an inputrc file
    - '"\C-o": "> output"'
    - 'set completion-ignore-case on'
z: false                  # turn on z, which jumps to a directory you use often
source:                   # scripts to run, relative to the directory of the file
  - functions.sh
```

Put functions in a bash script, and name the script under `source`.
`--norc` turns the file off.

hail applies the settings in this order: `env`, the prompts and the history,
`set`, `shopt`, `aliases`, `editor.vi`, `editor.style`, `editor.bindings`,
`z`, and then the scripts of `source`. A script can change what the keys set.

### Applets

An applet is a command that hail holds in its own binary, such as `ls`, `sed`,
`tar`, `ssh`, `python3` or `perl`. When you start hail as `hail`, and `PATH`
has no program of a name, hail runs the applet of that name:

```bash
hail -c 'python3 -c "print(6 * 7)"'
```

A program on `PATH` wins over the applet. To run the applet in any case, name
it on the command line:

```bash
hail --applet=ls -l
```

Each applet also builds as a program of its own, without the rest of hail:

```sh
go install github.com/xo/hail/cmd/date@latest
```

A link to hail with the name of an applet also runs the applet:

```bash
ln -s "$(command -v hail)" ~/bin/jq
```

hail can make such a link for each of its applets in a folder that exists, and
remove them again. It never replaces a file that is there, and it removes only
links to itself. `--list-applets` prints the names:

```bash
hail --install-links="$HOME/hail-applets"
```

```bash
hail --remove-links="$HOME/hail-applets"
```

[docs/TURTLE.md](docs/TURTLE.md) compares the applets with the programs of
charmbracelet/turtle.

`shopt -u applet_fallback` turns off the applets that have no link. The
option is off when hail starts as `bash`, `sh` or `rbash`, and `config.yaml`
can turn it off under `shopt`.

Build tags choose the applets of a build:

| Tags | Applets |
| --- | --- |
| None | Every applet |
| `no_applets` | None |
| `no_applets,applet_ls,applet_cp` | `ls` and `cp` only |
| `no_applet_python,no_applet_python3,no_applet_perl` | Every applet but Python and Perl |

```bash
CGO_ENABLED=0 go build -tags no_applets .
```

On Linux on amd64, a build without symbols is 90 MB with every applet, 34 MB
without Python and Perl, and 12 MB with none. TinyGo and the browser build
have no Python and no Perl. A build by TinyGo has `curl` and `wget` only in the
browser. There they reach the sites that allow it. A build by TinyGo and the
browser build have no `dig`, no `drill` and no `nslookup`.
[applets/manifest.yaml](applets/manifest.yaml) lists the applets.

### Jumping to a directory with z

`z: true` turns on `z`, which works as [z.sh][z] does in bash.
`shopt -s hailz` turns it on in a shell, and `shopt -u hailz` turns it off.
In the browser build, `z` is on, because the page writes a `config.yaml`
with `z: true`. At each
prompt, hail records the working directory in the file `~/.z`. `z foo` then
changes to the directory that matches `foo` and that you use most often and
most recently:

```bash
z foo        # go to the best directory that matches foo
z foo bar    # go to the best directory that matches foo, and then bar
z -l foo     # list the directories that match foo, with their ranks
z -e foo     # print the best match, and stay
z -r foo     # rank by how often you used a directory
z -t foo     # rank by how recently you used a directory
z -c foo     # match only below the working directory
z -x         # remove the working directory from ~/.z
```

`z` is a builtin of hail, written in Go, and hail runs no script for it. It
reads the variables of z.sh: `_Z_DATA`, `_Z_MAX_SCORE`, `_Z_EXCLUDE_DIRS`
and `_Z_OWNER`. Before each prompt, hail records the physical directory, or
the logical one when `_Z_NO_RESOLVE_SYMLINKS` is set, and nothing when
`_Z_NO_PROMPT_COMMAND` is set. `_Z_EXCLUDE_DIRS` is an array, so set it in
a script of `source`. `_Z_CMD` changes only the name in the help of
`z -h`, because the builtin is always named `z`. `z -l` and `z -h` write
to the standard error, as the function `_z` of z.sh does, so pipe the list
with `z -l 2>&1 | less`. hail and bash with z.sh can share the same
`~/.z`.

hail reads your inputrc file first, and then the lines of
`editor.bindings`, as one more inputrc file. So a binding in `config.yaml`
replaces a binding of the same keys in your inputrc. Each line is a line
that you can give to `bind`. Write each line in single quotes, so that YAML
keeps each backslash.

## Styles

hail colors the line as you type it, with a style of [transit][transit]. It
bundles the 168 styles of transit, and the default style is `onedark`.

<p align="center">
  <img src="docs/demos/colors.png" alt="A for loop on the line of hail, in the colors of onedark: the comment in gray italics, the keywords in purple, the commands in blue and the strings in green" width="80%"/>
</p>

To list the styles, and to see one before you choose it, run:

```bash
hail --list-styles
hail --preview-style dracula
```

To choose a style, name it under `editor.style`. `editor.style` also takes
the path of a JSON style file in the form of transit, relative to the
directory of `config.yaml`. `editor.styles` changes the style of one kind of
word: `comment`, `constant`, `embedded`, `function`, `keyword`, `number`,
`operator`, `property` or `string`. An empty value takes the color off. Put
a value that holds `#` in quotes, because YAML starts a comment at ` #`:

```yaml
editor:
  style: dracula
  styles:
    comment: 'italic #6272a4'
    keyword: bold ansi-fuchsia
    string: ''
```

hail draws each color as the style gives it when `COLORTERM` is `truecolor`
or `24bit`, and the nearest color on a terminal of 256 or 16 colors. It
keeps the background of the terminal, so choose a dark style for a dark
terminal. `NO_COLOR` and `editor.color: false` turn the colors off.

<p align="center">
  <img src="docs/demos/config.gif" alt="hail reads config.yaml: the prompt, an alias and the style dracula. hail --list-styles lists the styles, and hail --preview-style dracula shows a sample in that style" width="80%"/>
</p>

## The interactive shell

On a terminal, hail edits each line with [rline][rline], and reads the key
bindings of your inputrc file. It shows `PS1` and `PS2` with the escapes of
bash, and runs `PROMPT_COMMAND` and `PS0`. Tab completes commands, files
and variables, and the arguments of a command that `complete` names, so the
functions of bash-completion work. The history follows `HISTFILE`,
`HISTSIZE`, `HISTCONTROL`, `HISTIGNORE` and `HISTTIMEFORMAT`, and `!!` and
the other history references expand.

<p align="center">
  <img src="docs/demos/history.gif" alt="Up brings back the commands before, Ctrl-R finds a command by a part of it, and history lists the commands" width="80%"/>
  <img src="docs/demos/vi.gif" alt="After set -o vi, Esc and the keys of vi change words of the line" width="80%"/>
  <img src="docs/demos/jobs.gif" alt="Ctrl-Z stops less, sleep runs in the background, jobs lists both, and fg brings less back" width="80%"/>
</p>

The keys of bash work, among them:

| Keys | What they do |
| --- | --- |
| Up, Down, Ctrl-R | Go through the history, and search it |
| Tab | Complete the word at the cursor |
| Esc /, Esc !, Esc $, Esc ~, Esc @ | Complete a file, a command, a variable, a user or a host |
| Ctrl-X Ctrl-E | Edit the line in `$VISUAL` or `$EDITOR`, and run it |
| Esc Ctrl-F, Esc Ctrl-B | Move over a shell word, where a quoted string is one word |

`bind` and `set -o vi` change the keys at once, and `bind -x` binds a key to
a shell command that can read and change `READLINE_LINE`. A few functions of
bash are not in hail yet, such as `shell-expand-line` and `magic-space`.

On Unix, hail has job control, as bash has. Ctrl-Z stops the command that
runs, and `jobs`, `fg`, `bg`, `disown`, `wait` and `kill` take job specs
such as `%1` and `%+`. hail reports a job that ended or stopped before the
next prompt.

## Windows

hail runs natively on Windows. It finds a program by the extensions of
`PATHEXT`, and runs a script with a `#!` line through the program that the
line names, as Git for Windows does, so `#!/usr/bin/env python3` runs
`python3.exe`. It reads scripts with CRLF line ends. It shows paths as Git
Bash does, as in `/c/Users`.

`<(command)` and `>(command)` give the path of a temporary file, because no
program of Windows can open `/dev/fd/N`. Windows cannot stop a process, so
Ctrl-Z, `fg` and `bg` do not work there. A build of TinyGo for Windows is
not supported.

## Related projects

| Project | What hail takes from it |
| --- | --- |
| [xo/ox][ox] | Command line parsing, configuration files, help and completion scripts |
| [xo/rline][rline] | Line editing, history and completion |
| [xo/inputrc][inputrc] | The reader of inputrc files, which rline uses |
| [xo/transit][transit] | A pure Go port of tree-sitter, with a bash grammar for highlighting |
| [xo/terminfo][terminfo] | The color depth of the terminal |
| [xo/usql][usql] | The peer whose conventions hail follows, such as `config.yaml` |
| [reubeno/brush][brush] | The parser, the interpreter and the tests that hail ports |

## Contributing

Report a bug, ask a question, or propose a feature in
[Discussions](https://github.com/xo/hail/discussions).
[CONTRIBUTING.md](CONTRIBUTING.md) says how to build hail and run its
tests. The design is in [docs/DESIGN.md](docs/DESIGN.md), where hail stands
is in [docs/PLAN.md](docs/PLAN.md), the known work is in
[docs/BACKLOG.md](docs/BACKLOG.md), and each decision is in
[docs/decisions](docs/decisions/README.md).

## License

hail is under the [MIT license](LICENSE). The file `LICENSE` in a release also
holds the licenses of the code that hail links. The YAML test cases that come from
brush keep the MIT notice of brush. No file of GNU bash is in this
repository. The applets `rar` and `unrar` use `compress/rar` of
[xo/magic](https://github.com/xo/magic), which is under the
[Apache License 2.0](https://github.com/xo/magic/blob/v0.13.0/compress/rar/LICENSE).

[brush]: https://github.com/reubeno/brush
[inputrc]: https://github.com/xo/inputrc
[ox]: https://github.com/xo/ox
[rline]: https://github.com/xo/rline
[terminfo]: https://github.com/xo/terminfo
[tinygo]: https://tinygo.org
[transit]: https://github.com/xo/transit
[usql]: https://github.com/xo/usql
[z]: https://github.com/rupa/z
