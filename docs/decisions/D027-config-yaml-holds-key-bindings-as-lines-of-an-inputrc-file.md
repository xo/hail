# D27. config.yaml holds key bindings as lines of an inputrc file

Status: Decided.

An agent proposed this on 2026-11-28, in W15. The maintainer accepted it
on 2026-12-27.

D19 says when hail reads `config.yaml`, and D14 says that its key bindings
apply after the inputrc file of the user. This decision names the keys of
the file, and the form of its key bindings.

## The keys

Every key is optional. A key that the file does not set leaves the shell as
it is.

| Key | What it sets |
| --- | --- |
| `prompt`, `prompt2` | `PS1` and `PS2` |
| `env` | Variables to set and export, by name |
| `set` | Options of `set -o` to turn on |
| `shopt` | Options of `shopt` to turn on |
| `aliases` | Aliases, by name |
| `history.file`, `history.size`, `history.file_size` | `HISTFILE`, `HISTSIZE` and `HISTFILESIZE` |
| `history.control`, `history.ignore` | `HISTCONTROL` and `HISTIGNORE`, as lists that hail joins with `:` |
| `editor.vi` | vi mode, as `set -o vi` sets it |
| `editor.color` | Whether hail colors the line as the user types it |
| `editor.style` | The style of the colors: a bundled style by its name, or a style file by its path (D33) |
| `editor.styles` | The style of each kind of word in the colors |
| `editor.bindings` | Key bindings, as the lines of an inputrc file |
| `source` | Bash scripts to run after the settings, relative to the directory of the file |

These are the keys of the first draft of W10, with `editor.bindings` added.

hail applies the keys in this order: `env`, the prompts and the history,
`set`, `shopt`, `aliases`, `editor.vi`, `editor.style`, `editor.bindings`,
and then the scripts of `source`. So a binding goes to the keymap of vi mode when
`editor.vi` is true, and a script can change what the keys set.

## The key bindings

`editor.bindings` is a list of strings. Each string is one line of an
inputrc file. hail reads the list as one more inputrc file, after the file
of the user:

```yaml
editor:
  bindings:
    - '"\C-o": "> output"'
    - 'set completion-ignore-case on'
    - 'set keymap vi-command'
    - '"z": end-of-line'
```

A binding replaces a binding of the same keys in the inputrc file of the
user. A `set keymap` line applies to the lines after it, and `$if` works as
in an inputrc file. Each line is also a line that the user can give to
`bind`, and `bind -p` and `bind -s` show what the lines bound.

The other forms were these:

- A map of a key sequence to a function. It cannot name a keymap or set a
  variable, and a macro still needs quotes to differ from a function. ox
  reads a map of strings only, so a map for each keymap needs a key of its
  own for each keymap.
- One string, in a block of YAML. It reads the same as the list, but an
  error in it names a line of the block, which the user does not see as a
  line of the file.

A list of lines takes the syntax that the user knows from inputrc and from
`bind`, with no new syntax to learn and to document.
