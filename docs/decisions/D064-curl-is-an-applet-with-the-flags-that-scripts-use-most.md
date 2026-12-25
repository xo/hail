# D64. curl is an applet with the flags that scripts use most

Status: Decided. Amends rule 1 of D47 for this applet only. Amended by D78 for a build by TinyGo, and by D80 for the browser build.

The maintainer decided on 2026-12-19 that `curl` is an applet. curl has
hundreds of options and many protocols, so the applet does not follow all
of it. W159 holds the work.

## The rules

- The applet supports the flags and the features that scripts use most,
  over HTTP and HTTPS. W159 lists them, and docs/APPLETS.md lists what is
  out.
- For a supported flag, the applet does what curl does: the same body, the
  same exit status, and the same meaning of the output.
- The output need not match curl byte for byte. This holds for the meter of
  progress, the text of `-v`, and the text of an error. The body of a
  response, the headers that `-i` and `-D` print, and the variables of
  `-w` keep the form of curl, because scripts read them.
- A flag that the applet does not support ends the applet with a message
  that names the flag and with the exit status of curl for an option that
  it does not know, so that a script does not go on with a wrong result.

## Why

Scripts, Dockerfiles and CI jobs call curl to download files and to call
HTTP APIs, with a small set of flags. Go's net/http does that part. The
rest of curl is large, and a small image seldom needs it.
