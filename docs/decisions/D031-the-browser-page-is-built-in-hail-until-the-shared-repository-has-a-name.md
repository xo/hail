# D31. The browser page is built in hail until the shared repository has a name

Status: Decided. Amends D21.

The maintainer decided on 2026-11-29 to build the host page of the browser
build inside hail for now, in one folder that moves to the shared repository
of D21 once a maintainer names it. The folder holds the page, the Web Worker
and the tool that packs a build and the page into static files. It imports
no package of hail where it can avoid one, so that it moves without change.

On the same day, the maintainer decided two more things for the page:

- The page draws the terminal with ghostty-web, the parser of Ghostty built
  to WebAssembly with the interface of xterm.js, in place of xterm.js.
  Ghostty's own `libghostty-vt` parses the terminal and keeps its state, but
  has no renderer and no input, so the page cannot use it alone. The page
  can move to the WebAssembly build of Ghostty when Ghostty publishes one.
- A Go test drives the page in Chrome with chromedp. The test lives in the
  module `github.com/xo/hail/test`, in the folder `test/`, as in other `xo`
  repositories, so that chromedp is not a dependency of hail.

The name of the shared repository is still open question 2 in
[PLAN.md](../PLAN.md).
