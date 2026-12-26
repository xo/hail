# D91. btop is an applet that shows the system without GPUs

Status: Decided.

The maintainer asked for `btop` on 2026-12-26 (W260). The goal is a monitor
that a user of btop 1.4.8 knows how to use. It is not a copy of each feature.
This decision says what the applet holds. The maintainer accepted it the same day,
and rule 3 with it.

## The rules

1. `btop` is an applet, with btop 1.4.8 as its reference. The flags, the
   messages, the keys, the boxes and the format of `btop.conf` are those of the
   reference.
2. The code is written for hail. btop is under the Apache License 2.0, and no
   file, no text of its help and no theme comes from it. The theme that hail
   starts with has colors of its own.
3. `btop` reads and writes `~/.config/btop/btop.conf`, the file of the
   reference. A person has one configuration for both programs. hail keeps
   each option that it does not use, and each one that it does not know.
4. `btop` reads the theme files of the user and of an installed btop. The
   option `color_theme` takes the names that the reference takes.
5. GPUs are out. Each maker has a library of its own in C, which hail cannot
   call (hard rule 2). The box `gpu` never shows.
6. A battery and temperatures are in where one read of the system gives them.
   They are out where hail needs a framework or a driver for them.
7. The part `Counters` of `applet.Host` gives the counters of the disks and of
   the network interfaces, the speed of the processors, the temperatures and the
   battery. The other numbers come from the parts that `top` and `df` use.
8. `btop` sends to the terminal only the cells that changed since the last
   frame.
9. A signal goes to a process after a question, and the first answer is no.
   The menus `signals` and `Nice` need Enter.

## What this changes

The manifest gets the package of the row `btop`. The browser build has no
`btop`, because it has no processes. DragonFly BSD has no `btop`, because hail
cannot read its processes. APPLETS.md lists what each other system lacks.
