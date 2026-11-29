# D20. hail has a browser build that a person can try

Status: Decided.

The maintainer decided on 2026-11-28 that hail has an interactive build that
runs in a web browser. A person can try hail from its documentation without
installing it. The build serves for demonstration and for the documentation.

The build has no processes. Builtins and functions run, and an external
command fails with a clear message. The terminal, the files and the interrupt
come from the host page.

The design is in [DESIGN.md](../DESIGN.md), under The browser build. Gemini,
DeepSeek and Astra agreed on it on 2026-11-28. The questions that stay open
are in [PLAN.md](../PLAN.md).

usql can run in a browser with the same design, and the notes on it went to
usql on the same day. A SQLite driver for the browser belongs to usql, and is
outside the scope of hail.
