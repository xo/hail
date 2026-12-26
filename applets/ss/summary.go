package ss

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// counts holds what ss -s prints. A count that the system does not give is
// unknown.
type counts struct {
	total, inuse, orphans, waiting, established int
	// closed is the count of the sockets of TCP without a connection.
	closed int
	// rows holds the counts of each protocol for IPv4 and IPv6: RAW, UDP, TCP
	// and FRAG.
	rows [4][2]int
}

// unknown is a count that the system does not give. ss shows - for it.
const unknown = -1

// count returns the text of the count n.
func count(n int) string {
	if n == unknown {
		return "-"
	}
	return strconv.Itoa(n)
}

// summaryNames are the names of the protocols of the summary. INET, the sum of
// the first three, comes before the last one.
var summaryNames = [4]string{"RAW", "UDP", "TCP", "FRAG"}

// summary prints the counts of the sockets. Linux gives them in the files
// sockstat, sockstat6 and snmp of /proc/net. On another system, ss counts
// the sockets that the system lists.
func (s *ss) summary() error {
	c, err := s.procCounts()
	if err != nil {
		if c, err = s.listCounts(); err != nil {
			return err
		}
	}
	tcp := c.inuse + c.waiting
	_, _ = fmt.Fprintf(s.out, "Total: %d\nTCP:   %d (estab %d, closed %d, orphaned %s, timewait %d)\n\n",
		c.total, tcp, c.established, c.closed, count(c.orphans), c.waiting)
	_, _ = s.out.WriteString("Transport Total     IP        IPv6\n")
	line := func(name string, v4, v6 int) {
		sum := v4 + v6
		if v4 == unknown {
			sum = unknown
		}
		_, _ = fmt.Fprintf(s.out, "%s\t  %-9s %-9s %-9s\n", name, count(sum), count(v4), count(v6))
	}
	var inet [2]int
	for i, name := range summaryNames {
		if name == "FRAG" {
			line("INET", inet[0], inet[1])
		}
		line(name, c.rows[i][0], c.rows[i][1])
		inet[0], inet[1] = inet[0]+max(0, c.rows[i][0]), inet[1]+max(0, c.rows[i][1])
	}
	return s.out.WriteByte('\n')
}

// procCounts reads the counts from /proc/net. Only the first file must be
// there.
func (s *ss) procCounts() (counts, error) {
	var c counts
	if s.inv.Host.Procs == nil {
		return c, applet.ErrNotFound
	}
	buf, err := s.inv.Host.Procs.ReadFile(0, "net/sockstat")
	if err != nil {
		return c, err
	}
	first := sockstat(buf)
	buf, _ = s.inv.Host.Procs.ReadFile(0, "net/sockstat6")
	second := sockstat(buf)
	c.total = first["sockets used"]
	c.inuse, c.orphans, c.waiting = first["TCP alloc"], first["TCP orphan"], first["TCP tw"]
	for i, name := range summaryNames {
		c.rows[i] = [2]int{first[name+" inuse"], second[name+"6 inuse"]}
	}
	c.closed = c.inuse + c.waiting - c.rows[2][0] - c.rows[2][1]
	buf, _ = s.inv.Host.Procs.ReadFile(0, "net/snmp")
	c.established = established(string(buf))
	return c, nil
}

// sockstat reads the lines of a file such as /proc/net/sockstat, where a name
// comes before pairs of a word and a number.
func sockstat(buf []byte) map[string]int {
	m := make(map[string]int)
	for line := range strings.Lines(string(buf)) {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		for i := 0; i+1 < len(f); i += 2 {
			if n, err := strconv.Atoi(f[i+1]); err == nil {
				m[name+" "+f[i]] = n
			}
		}
	}
	return m
}

// established returns the count CurrEstab of /proc/net/snmp, where a line of
// names comes before the line of the numbers.
func established(text string) int {
	var names []string
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "Tcp:" {
			continue
		}
		if names == nil {
			names = f
			continue
		}
		for i, name := range names {
			if name == "CurrEstab" && i < len(f) {
				n, _ := strconv.Atoi(f[i])
				return n
			}
		}
	}
	return 0
}

// listCounts counts the sockets that the system lists. The total and the row
// INET hold the kinds that the system lists. No list tells of an orphan or of
// a fragment.
func (s *ss) listCounts() (counts, error) {
	c := counts{orphans: unknown}
	c.rows[3] = [2]int{unknown, unknown}
	table := s.inv.SocketTableOf()
	for _, k := range []struct {
		kind applet.SocketKind
		row  int
	}{{applet.SocketRaw, 0}, {applet.SocketUDP, 1}, {applet.SocketTCP, 2}, {applet.SocketUnix, -1}} {
		list, err := table.ListSockets(s.ctx, applet.SocketQuery{Kind: k.kind})
		if err != nil {
			if k.kind == applet.SocketTCP {
				return c, failure("%s", applet.ErrorText(err))
			}
			if k.row >= 0 {
				c.rows[k.row] = [2]int{unknown, unknown}
			}
			continue
		}
		c.total += len(list.Sockets)
		if k.row < 0 {
			continue
		}
		for i := range list.Sockets {
			x := &list.Sockets[i]
			if k.kind == applet.SocketTCP {
				c.inuse++
				switch x.State {
				case applet.SocketTimeWait:
					c.inuse--
					c.waiting++
				case applet.SocketEstablished, applet.SocketCloseWait:
					c.established++
				case applet.SocketClosed:
					c.closed++
				}
			}
			c.rows[k.row][x.Family/6]++
		}
	}
	return c, nil
}
