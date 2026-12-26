package nmap

import (
	"fmt"
	"io"

	"github.com/xo/hail/applets/internal/services/iana"
)

// writeVersion writes the version of the applet. It is not the line of the
// reference, as D53 has it for the other applets, because the license of Nmap
// gives no right to its name (D93).
func writeVersion(w io.Writer) error {
	_, err := fmt.Fprintf(w, `%s
This is the port scanner of hail, under the MIT license. It is not Nmap, and it
holds no code and no data of Nmap. It takes some of the options of Nmap, and
writes the same forms of output.
Names of ports: /etc/services, or the registry of IANA of %s.
`, program(), iana.Updated)
	return err
}

// writeUsage writes the short lines of usage.
func writeUsage(w io.Writer) {
	_, _ = io.WriteString(w, "Usage: nmap [OPTION]... TARGET...\nTry 'nmap --help' for the list of the options.\n")
}

// writeHelp writes the help.
func writeHelp(w io.Writer) error {
	_, err := fmt.Fprintf(w, `Usage: nmap [OPTION]... TARGET...
Find the hosts of a network that are up, and the TCP ports that are open.

This is the port scanner of hail. It is not Nmap, and has only the options
below. Scan only the hosts that you have permission to scan.

A TARGET is a name, an address, a network such as 192.0.2.0/24, or an address
with lists and ranges such as 192.0.2.1-20,30.

Targets:
  -iL FILE                 read targets from FILE, or from the input for -
  --exclude LIST           leave out these targets, with commas between them
  --excludefile FILE       leave out the targets in FILE
  -6                       scan addresses of IPv6
  -n                       ask DNS for no name of an address
  -R                       ask DNS for the name of each address, also of a host
                           that is down

What to do:
  -sT                      connect to the ports of each host that is up. This
                           is what nmap does without an option, also for root
  -sn                      only find the hosts that are up
  -sL                      only list the targets, and send them nothing
  -Pn                      take each host as up, and scan it

A host is up when it answers an echo request of ICMP, or a connection to port
80 or 443. If you cannot send ICMP, only the connections count.

Ports:
  -p LIST                  scan these ports, such as 22,80-90,http*. -p- scans
                           each port from 1 to 65535
  --exclude-ports LIST     leave out these ports
  -F                       scan the %d most common ports
  --top-ports N            scan the N most common ports
  -r                       scan the ports in their order, and not at random

Without -p, the scan takes the ports below 1024 that have a name, and a list of
common ports above them. The lists of common ports are those of hail. So
without -p, this scan can find other ports than Nmap finds. -p- scans the same
ports in both.

Pace. A TIME is in seconds, or ends in ms, s, m or h:
  -T N                     go from 0, the slowest, to 5, the fastest. 3 is the
                           pace without this option
  --min-rate N             send at least N probes in a second
  --max-rate N             send at most N probes in a second
  --max-retries N          ask a silent port again at most N times
  --host-timeout TIME      give up on a host after TIME. 0 is no limit
  --scan-delay TIME        wait TIME between two probes to a host
  --max-parallelism N      wait for at most N answers at the same time

Output:
  -oN FILE                 write the normal form to FILE
  -oG FILE                 write one line for each host, for grep
  -oX FILE                 write XML
  -oA NAME                 write NAME.nmap, NAME.gnmap and NAME.xml
  --open                   show only open ports, and hosts that have one
  --reason                 show why a host or a port has its state
  -v                       show more. -vv or -v2 shows still more
  -h, --help               show this help
  -V, --version            show the version

The FILE - is the standard output. A FILE can hold %%H, %%M, %%S, %%m, %%d, %%y, %%Y,
%%T, %%R and %%D for the time of the start.
`, fastPorts)
	return err
}
