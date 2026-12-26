# D88. mtr is an applet that sends ICMP only

Status: Decided.

The maintainer asked for `mtr` on 2026-12-26. [APPLETS.md](../APPLETS.md)
leaves `traceroute` out, as a client that is rare or differs between
distributions. `mtr` has one source, so it has one reference: mtr 0.96. This
decision says what the applet holds. The maintainer accepted it the same day.

## The rules

1. `mtr` is an applet, with mtr 0.96 as its reference. `traceroute` and
   `traceroute6` stay out.
2. The code is written for hail. mtr is under the GPL, so no code, no table
   and no text of its help comes from it. The formats of its reports are the
   same, because scripts read them.
3. `mtr` sends echo requests of ICMP, through the part `Pinger` of the host
   that `ping` uses (W256). It never needs a program that is setuid root, as
   `mtr-packet` of the reference is on some systems.
4. The probes of UDP, TCP and SCTP (`-u`, `-T`, `-S`) are out. The answer to
   such a probe is a message of ICMP, which only a raw socket gets on macOS
   and on the BSD systems. Linux gives it without one, so W257 keeps this
   open.
5. The owner and the number of a network (`-y`, `-z`) are in. The maintainer
   decided this on 2026-12-26, because the lookup runs only when a user asks
   for it. The address of each router then goes to the DNS service of the
   company Team Cymru, through the DNS server of the system. Its zones are
   `origin.asn.cymru.com` and `origin6.asn.cymru.com`, the defaults of the
   reference. `--ipinfo_provider4` and `--ipinfo_provider6` name another
   service. Without `-y` or `-z`, and before the key `y` or `z` of the screen,
   `mtr` asks for nothing. It asks for private and reserved addresses too, as
   the reference does. The text of `--help` and the help of the screen name the
   service.
6. `mtr` looks for the names of the routers in DNS, as the reference does.
   `-n` stops it.

## What this changes

The manifest gets the row `mtr` and the reference `mtr`. No row of BusyBox or
coreutils changes. The browser build has no `mtr` and no `ping`, because a
page cannot send ICMP.
