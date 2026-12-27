# D33. The line takes the colors of a style of transit, and onedark is the default

Status: Decided.

The maintainer asked on 2026-11-29 that hail use the styles of transit, with
onedark as the default, and show them in the documentation. An agent chose
the keys and the options below on the same day. The maintainer accepted them
on 2026-12-27.

hail colors the line with a style of the module `github.com/xo/transit/styles`.
`config.yaml` names the style under `editor.style`, by the name of a bundled
style or by the path of a style file. `editor.styles` changes the style of
one kind of word over it. With no `editor.style`, the style is onedark. A
style that hail cannot find or read gives a warning, and hail uses onedark.

hail gives rline the colors of the style as the style writes them. rline
reduces them to the colors of the terminal and honors `NO_COLOR` and
`TERM=dumb`, so hail does not find the colors of the terminal itself.

hail does not link the whole module, which holds 600 KB of JSON.
`repl/bundled.go` holds the entries of the capture names of the bash query
for each style. A test makes the file from the module at the version of
go.mod. If transit gives a way to link one style without the others, hail
drops the file.

`--list-styles` and `--preview-style` list and show the styles. hail takes
them only under a name other than bash or sh (D19). The browser page takes
its background, foreground and cursor from the style that `session.json`
names, onedark by default.

The other forms were these:

- A builtin. It would take a name that a command on the path can have, and
  it would differ from bash.
- The whole module linked. It made the build of Go 650 KB larger and the
  build of TinyGo 770 KB larger.
- Only onedark built in. A person could not choose a bundled style by its
  name.
