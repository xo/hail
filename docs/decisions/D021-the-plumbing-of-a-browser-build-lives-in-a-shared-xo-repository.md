# D21. The plumbing of a browser build lives in a shared xo repository

Status: Decided. Amended by D31.

The maintainer decided on 2026-11-28 that the plumbing of a browser build goes
in a new repository in the `xo` namespace, which hail and usql both use. The
plumbing is:

- The host page, which draws the terminal with xterm.js.
- The protocol between the page and the Web Worker that runs the program.
- The console package in Go, which gives the program the bytes that the user
  types, its output, the size of the terminal and the interrupt.
- The adapters for files in the storage of the browser.
- A tool that packs a build and the page into a folder of static files.

The repository holds only the plumbing. A registry of commands, a database
driver and a configuration format stay in each program. All three models said
so on 2026-11-28.

The repository imports neither hail nor usql. Its name is not chosen yet. It
is open question 2 in [PLAN.md](../PLAN.md). usql holds the same plan as its
W84.
