# D83. hail holds the authorities of Mozilla for a system with none

Status: Decided.

`curl` and `wget` check the certificate of a server of HTTPS against the
certificate authorities that the system trusts. A bare Linux system, such as a
new container, has no list of them, and every connection of HTTPS failed there.
The maintainer decided on 2026-12-25 that hail holds a list of its own for such
a system.

## The rules

1. `--cacert` of curl and `--ca-certificate` of wget name the authorities
   first. For curl, `CURL_CA_BUNDLE` follows.
2. `SSL_CERT_FILE` names a file of authorities, and `SSL_CERT_DIR` names
   folders of them. They take the place of the authorities of the system. An
   `export` in the shell counts.
3. Without these, hail trusts the authorities of the system. It reads them
   from the files and the folders where the systems keep them, such as
   `/etc/ssl/certs/ca-certificates.crt`. Windows and macOS check the
   certificate themselves.
4. If the system has no authority at all, hail trusts the list of Mozilla that
   it holds.

hail reads the files of the system through its own file system (D23), and
again for each connection. So an old hail on a system with updates trusts the
list of the last update, and so does a shell that started before that update.
The package `crypto/x509` of Go reads the files once for the life of a process,
and not through the file system of hail.
`TestRootsChangeInSession` in `interp` changes the list while a shell runs, and
checks the next `curl` and `wget` of that shell.

An option or a variable whose file is missing never leads to the list of hail,
because the user chose whom to trust. A build by TinyGo has no HTTPS (D78).

## Negative serial numbers

RFC 5280 asks for a positive serial number in a certificate, and the public
authorities follow it. No certificate in the lists of Mozilla and of Chrome had
a negative one on 2026-12-25. Some old servers of private networks have one.
Since release 1.23, Go refuses such a certificate before any check, so even
`curl -k` failed where curl and GNU wget connect. `go.mod` sets
`x509negativeserial=1`, and hail accepts the number. It still checks who
signed the certificate, its dates and its name.

## The list

The list is the package `golang.org/x/crypto/x509roots/fallback/bundle` of the
project of Go. Debian and Arch Linux package the list of Mozilla too, so a bare
system accepts the same servers as a full one. Mozilla trusts some authorities
only for the certificates that they made before a date, and the package keeps
that rule. The list of Chrome is shorter. Google keeps it for Chrome, and no
package of Go holds it.

The list adds about 140 KB to a binary. It is as old as the binary, so on a
bare system an old hail can trust an authority that Mozilla removed later. For that reason, a
release takes the newest list (CONTRIBUTING.md), and the package
`ca-certificates` of the system stays the better choice for a system that
lives long.
