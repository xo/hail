# D87. whois asks IANA for the server

Status: Decided.

The maintainer asked on 2026-12-26 for the applet `whois`, and that it does not
copy the table of servers of its reference. The client of the whois package
finds a server in that table, which is under the GPL. This decision holds what
the applet does in its place. The maintainer accepted it the same day.

## The choice of the server

The first rule that fits gives the server:

1. The server of `-h`.
2. With `-I`, `whois.iana.org`. It gets the whole object, and then the server
   that it names gets the object too.
3. With a flag for a server of the RIPE kind, such as `-r`, `whois.ripe.net`.
4. The server that `/etc/whois.conf` gives for the object.
5. For a handle, the registry that its form names, such as `-RIPE` at its end.
   For another handle, the server of `WHOIS_SERVER`, or `whois.arin.net`.
6. For a domain, an address, a prefix or an AS number, the server that
   `whois.iana.org` names.

Rules 1 to 4 are those of the reference. The applet names the servers of the
five registries of addresses, and the few servers whose query has a form of its
own. These names come from the manual page of the reference, from its answers
to test servers and from the documents of the registries. None comes from the
table.

## What IANA learns

A query to `whois.iana.org` goes over the network with no encryption, and names
what the user looks for. So the applet sends only what the answer depends on:
the last label of a domain, the first 8 bits of an address of IPv4, and the
first 32 bits of an address of IPv6. An AS number goes there whole.

## Referrals

- After the registry of a domain, the applet asks the server of the registrar,
  when the answer names one and has no data of the registrant. After
  `whois.arin.net`, it asks the server of the line `ReferralServer`.
  `--no-recursion` turns both off.
- One run shows the answers of at most 5 servers, and asks no server twice.
- The name of a server from an answer is an address, or a name of DNS with a
  dot. So it never starts with `-` and holds no control character.
- The port is 43. Only the forms `whois://HOST:PORT` and `rwhois://HOST:PORT`
  of ARIN give another port, which must be 1024 or higher.

## Referrals into a private network

The answer of a server is data that another person wrote. A server on the
internet can name a host in the network of the user, and the applet then sends
a line of text to that host. So a referral of a server with a public address
leads only to a public address. The applet looks up the name one time, leaves
out the addresses of this host, of private networks, of links and of providers,
and connects to an address that is left. If none is left, it writes a message
and ends with the status 1. The reference connects to any address.

A referral of a server that is itself in a private network can lead to every
address. A company can run its own server, and its administrator chose what it
says.

## What it costs

- One more query for each object. It adds one round trip to the server of IANA.
- A domain below a registry of its own, such as `uk.com`, goes to the registry
  of the last label. `-h` or a line in `/etc/whois.conf` names the right server.
- The applet does not find a server when `whois.iana.org` does not answer. `-h`
  still works.
