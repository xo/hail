# D79. hail lists its applets, and makes and removes their links

Status: Decided. Amends D48 for the way that the links reach the disk.

D48 makes an applet a link on the disk, and leaves it to the user or to a
package to make the links. The maintainer decided on 2026-12-25 that hail does
this work too, with three options.

## The rules

- `hail --list-applets` prints the name of each applet of the build, one on
  each line.
- `hail --install-links=DIR` makes a link to hail in the folder DIR for each
  applet. The folder must exist. A link is symbolic. On Windows it is a hard
  link, because a symbolic link needs a privilege there.
- `hail --remove-links=DIR` removes these links.
- hail never replaces a file. When another file has the name of an applet, hail
  names that file, makes the other links, and ends with the status 1.
- hail removes only a file that has the name of an applet and that is hail
  itself. It never removes its own binary.
- Each option counts only as the first argument, and only under the name hail.
  bash has no option of these names, so a script of bash cannot meet them.
- The browser build has no disk that stays, and does not have the options.

## Why

A build holds more than 200 applets, and a loop over their names needs a list
of them. turtle, BusyBox and toybox each have a command for this work. The rules
of `--install-links` and `--remove-links` keep the programs of the system safe
when DIR is a folder such as `/usr/local/bin`.
