# D81. wget keeps its secrets from another origin

Status: Decided. Amends D51 for wget only.

The maintainer decided on 2026-12-25 that a redirect to another origin does not
get the secrets of the command line of `wget`. An origin is the scheme, the
host and the port of a URL. GNU Wget 1.25.0 sends them, which CVE-2021-31879
describes.

## The rules

- These are the secrets: the user and the password of `--user` and
  `--password`, with their other names `--http-user` and `--http-password`,
  and the headers `Authorization` and `Cookie` of `--header`.
- They go to the origin of the URL that the user gave. A redirect to the same
  origin gets them. A redirect to another origin does not.
- A redirect from HTTP to HTTPS on the same host leads to another origin, so
  it does not get them either. The applet `curl` has the same rule, and so has
  curl 8.24.0 (D64). To send the secrets, give the URL with `https`.
- A redirect that comes back to the first origin gets the secrets again, as in
  curl.
- The user and the password that the `Location` of a redirect holds go to that
  server. The password of the options does not join such a user.
- When the other origin asks for a user, `wget` says which origin gets the
  secrets, and ends with the status 6.
- Each URL of the command line and of `-i` is the first URL of its own fetch.

## Why

Who controls one server, or the network to it, can answer with a redirect. With
GNU Wget, that is enough to get the password of the user. curl closed the same
hole in 2018 for the header `Authorization`, and in 2022 for a change of the
port or the scheme.

The cost is a script that gives a user and a URL with `http` for a server that
moved to `https`. It works with GNU Wget, and fails with hail. An exception for
that change looks harmless. But the first request went over HTTP, so the answer
can come from anybody on the network, and the port 443 of a host can belong to
another program than the port 80. So the two applets keep one rule.

`TestRedirectSecrets` in `applets/wget` holds the answers of the applet. The
cases of `TestReference` where GNU Wget differs have the field `differs` with
the reason, and the test fails when the two answers become equal.
