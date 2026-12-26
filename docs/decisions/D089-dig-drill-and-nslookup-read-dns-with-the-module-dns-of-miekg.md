# D89. dig, drill and nslookup read DNS with the module dns of miekg

Status: Decided. Amends D78 for the builds that lack an applet.

The maintainer accepted the module `dns` of miekg for `dig` and `drill` on
2026-12-26, and named version 2 the same day. `nslookup` uses it too, because it
shares their engine. The path of version 2 is `codeberg.org/miekg/dns`, and the
pinned release is v0.6.158. W258 and W259 hold the work.

## The rules

1. The three applets share one engine, `applets/internal/dnsclient`. The
   module reads and writes the messages, and holds the types of the records and
   the check of a signature.
2. The clients, the servers and the reader of zone files of the module are not
   in use. They open connections and files by themselves. An applet reaches the
   network through the part `Sockets` of the host (D49). `appletvet` refuses
   those functions.
3. The engine checks each answer before it uses it. It checks the size, the
   pointers of the compressed names, the ID, the question and the server that
   sent it. The fuzz tests read hostile answers through the engine, not through
   the module alone.
4. `go.mod` pins the version of the module. When a new version needs a later Go
   than hail has, hail stays on the old one. TinyGo decides the version of Go
   of hail (D45).
5. A build by TinyGo, the browser build and a build for WASI have none of the
   three applets, because the module does not build there. Each lists the
   names. The command writes `hail: dig: command not available in TinyGo build`,
   or names the other build, and ends with the status 126, as `curl` does under
   TinyGo (D78).
6. A row of `applets/manifest.yaml` names this with `browser: false`,
   `tinygo: false` and the new field `wasip1: false`.

## The measurements

They are of 2026-12-26, on Linux on amd64, with Go 1.27.4 and TinyGo 0.45.0. The
growth is that of a hail without symbols that also reads one message with the
code of the row:

| Code | Growth of hail | Time at the start | Modules | TinyGo | js and wasip1 |
| --- | --- | --- | --- | --- | --- |
| `github.com/miekg/dns` v1.1.74 | 552,960 bytes | 0.07 to 0.13 ms | 1 | builds | builds |
| `codeberg.org/miekg/dns` v0.6.158 | 835,584 bytes | 0.10 to 0.11 ms | 1 | fails | fails |
| `golang.org/x/net/dns/dnsmessage` | 86,016 bytes | 0.03 ms | 0 | builds | builds |

hail starts in 7 to 10 ms, so the differences of the start do not show. With the
three applets and their engine, hail grows from 90,947,847 to 92,610,823 bytes,
which is 1,662,976 bytes. Both versions of `dns` have the license BSD-3-Clause.

## Why

- `dnsmessage` reads the data of 12 types of records, and has no DNSSEC. hail
  then holds the code for the others itself.
- The README of version 1 says that it gets specific fixes only, and that its
  repository goes into an archive later.
- Version 2 costs 0.3 MB more than version 1, and the builds of rule 5 lose the
  applets. A browser and WASI have no sockets of UDP for them. So the only build
  that loses something is that of TinyGo on Linux.

The README of version 2 says that it follows new releases of Go closely, and
that it can break its API before v1.0.0. Rule 4 is for that reason. A new
version needs a run of the tests of the engine and of the three applets.
