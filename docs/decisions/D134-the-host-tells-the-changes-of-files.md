# D134. The host tells the changes of files

Status: Proposed.

`entr` and `inotifywait` wait for changes of files (W337). Each system has its own calls for this. This file holds
the choices that the work made. A maintainer can still change them.

## The choices

1. The package `applet` holds one shared part, `Watcher` of `Host`. D49 forbids a call of the system in an applet.
   A test gives an applet a watcher of its own.
2. The part uses inotify on Linux, kqueue on macOS and the BSD systems, and `ReadDirectoryChangesW` on Windows,
   through `golang.org/x/sys`. The module `fsnotify` does the same, but it hides the events that `inotifywait`
   shows, such as the open and the close of a file.
3. The events have the values of inotify. The method `Knows` gives those that the system tells. An applet that needs
   another one ends with a message. It does not guess the event from others.
4. A queue that is full gives the event `WatchOverflow`, and each applet tells the user. inotify-tools does not tell
   the loss.
5. macOS has FSEvents, which watches a tree with one call. hail uses kqueue there, because FSEvents needs
   the frameworks of Apple, tells the changes late, and joins several changes of a file. The price is an open file for
   each entry of a watched directory.
6. Windows and kqueue tell no moves between two directories in one event. hail joins the two halves with kqueue
   when both directories are watched and the halves come together. Elsewhere a move is a delete and a create.
