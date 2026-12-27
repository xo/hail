# D52. A guest program runs as a copy of hail

Status: Decided. Amended on 2026-12-11 for builds that cannot start a process, and by D76 for the module. Amended by D95 for the standalone binaries.

A guest is a large Go program, such as `usql`, `kubectl` or
`podman-remote`, that a build links into hail. The maintainer proposed on
2026-12-06 that hail gives only the front end of such a tool, with ox or
with the tool's own parser, and calls into its packages. This decision
holds where that front end runs. The maintainer accepted it on
2026-12-27.

## The rules

- A guest always runs as a copy of hail started with the name of the
  guest, and never in the process of the shell. The maintainer decided
  this on 2026-12-06. The starter gives that process the exported
  variables, the directory and the descriptors of the shell, so the code
  of the guest sees them through the package `os`.
- The front end of a guest can be an ox command that oximport drafts from
  the tree of cobra commands, or the tool's own cobra tree. The choice is
  made for each guest. Either one runs in the copy of hail.
- The `init` functions of every package of a guest run at each start of
  the full binary, even when it runs as `cp`. A guest goes into the full
  binary only after an audit of those functions. Otherwise it ships as a
  binary of its own (D56).
- A guest needs no cgo (rule 2 of AGENTS.md). Full podman needs cgo, so
  only `podman-remote` is a candidate.
- The size that a guest adds is measured for each build (W88). The
  maintainer decided on 2026-12-06 that no build has a limit of size for
  now.

## Where hail cannot start a process

The maintainer decided on 2026-12-11 to link usql into a build of the
browser shell, for a live demo of usql on a web page. A page cannot start
a process, so there is no copy of hail to run a guest in. Where hail
cannot start a process (`proc.CanStart` is false), a guest runs in the
process of the shell, as an applet runs there:

- The guest takes its whole world from its `applet.Invocation`: the
  arguments, the descriptors, the directory, the environment, the files of
  `inv.FS`, the terminal of `inv.OpenSession` and the programs of
  `inv.Runner`. It never reads them from the package `os`.
- The guest can put its environment in the process while it runs, because
  nothing else in the browser build reads the environment of the process.
  It never changes the directory of the process.
- `hail`, `sh`, `bash` and `rbash` start a new shell in the process of the
  shell, so that a guest that runs `sh -c` gets one.

Where hail can start a process, a guest still runs as a copy of hail. The
module that adds the guest gives it with `app.WithApplets` (W86).

## Why

`client-go` reads `KUBECONFIG` and `HOME` with `os.Getenv`, and opens a
relative path from the directory of the process. hail never changes either
(D7). So in the process of the shell, `kubectl` sees the wrong ones.
klog has global flags, and kubectl starts plugins with `os/exec`. GPT-6
Astra and Gemini 3.1 Pro both said on 2026-12-06 that a copy of hail is the
honest default, and that an audit does not make a guest safe in the process
of the shell. The maintainer accepted this on the same day, so no audit
lets a guest run there. The copy still saves the disk of a second Go runtime and of
the modules that hail and the guest share. It does not save the start of a
process.
