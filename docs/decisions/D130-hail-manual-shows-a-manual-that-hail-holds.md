# D130. hail --manual=NAME shows a manual that hail holds

Status: Decided.

The maintainer decided on 2026-12-27 that hail shows the manual of tmux itself, also on Windows,
which has no `man` (W277). This decision gives the form of the command.

## The rules

1. `hail --manual=tmux` shows the manual of tmux. On a terminal, it opens in the applet `less`.
   Otherwise hail writes plain text.
2. The option counts only as the first argument, and only under the name `hail`, as the options
   of D79 do. Under `bash`, `sh` and `rbash` it is an invalid option.
3. A name without a manual ends with status 1 and a message. An empty name and a further argument
   end with status 2.
4. hail always uses its own `less`, and ignores `PAGER`. A build without `less` writes plain text.
5. A build without an applet does not hold the manual of that applet.

## The other forms

| Form | Why not |
| --- | --- |
| `help tmux` | bash answers `no help topics match` with status 1, so the builtin would differ from bash |
| `hail tmux --manual` | It already means "run the script `tmux`" |
| `tmux --manual` | A later tmux can give it another meaning (D108) |
| An applet `man` | A script that tests `command -v man` would find one that knows a single page. The manifest has `man` as Out |

An applet `man` can still come later, and use the same text.
