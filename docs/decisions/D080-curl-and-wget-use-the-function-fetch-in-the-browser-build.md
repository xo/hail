# D80. curl and wget use the function fetch in the browser build

Status: Decided. Amends D50, D64 and D78 for the browser build.

The maintainer decided on 2026-12-25 that the browser build holds `curl` and
`wget`, and accepted the limits of a browser that W242 lists. Before, the
build listed the two names, and they failed.

## The rules

- The two applets send their requests with `fetch`, the function of a browser
  for HTTP. They reach it through `Host.Fetch`, a part of the host (D49).
  Outside the browser build this part is nil, and the applets use `Sockets`
  and TLS as before.
- Both compilers build the two applets for the browser. The browser speaks
  TLS, so the reason of D78 does not hold there. `tinygo: false` in
  `applets/manifest.yaml` means a build by TinyGo outside a browser.
- An option that `fetch` cannot serve ends the applet with the status 2 and a
  message that names the option and the reason. It is never ignored. This also
  holds for the headers that a browser sets itself: `User-Agent`, `Referer`,
  `Cookie`, `Host` and the rest.
- A variable of `-w` that a browser does not tell ends `curl` in the same way,
  before it sends a request. `%{json}` gives `null` for it.
- `curl` without `-L` fails with the status 4 when the server answers with a
  redirect, and the message names `-L`. It writes no body, and `%{http_code}`
  is `000`.
- A request that fails names the likely cause: the site does not allow
  requests from other sites (CORS). CORS is the rule by which a site allows a
  page of another site to read its answers.
- A request carries nothing of the page: no cookie, no login and no address of
  the page. The browser keeps no copy of an answer.
- The body of an answer comes in parts, as the server sends it. The body of a
  request goes in one part.

[APPLETS.md](../APPLETS.md) lists each option and each limit.

## Why

A script that gets a wrong answer goes on, and a script that gets an error
stops. So an option such as `-k` or `-b` fails. A warning is easy to miss, and
a request without its cookie gives the page of a user who is not logged in.
The header `User-Agent` seldom changes an answer, but Chromium drops it with
no error, and one rule for all headers is easier to know.

A browser gives a program three ways to treat a redirect: follow it, fail, or
give an answer with no status, no `Location` and no body. `curl` without `-L`
prints the status and the body of the redirect. No way gives these. To follow
the redirect without `-L` would hide it from the user. A status of 302 that
the applet makes up would be a guess, because 301, 303, 307 and 308 look the
same. curl gives the status 4 for a feature that its build does not have.

The applets call `fetch` through `syscall/js`, and not through net/http. The
transport of net/http does not say that a browser hid a redirect, and it does
not give the limits of its own work. A part of the host also lets a test give
the applets a browser that is not there, on every system.

`fetch` of a browser sends the credentials of a page when the caller asks for
it. The shell of a page is not the page, so it asks for none.
