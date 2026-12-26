//go:build !tinygo && !js && !wasip1

package dnsclient

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// ConfPath is the file that names the servers of the system.
const ConfPath = "/etc/resolv.conf"

// ErrConf is the error of a [ConfPath] with an entry that is not right.
var ErrConf = errors.New("parse of " + ConfPath + " failed")

// maxConf bounds what ReadConf reads of the file.
const maxConf = 1 << 20

// Conf holds what the system says about its servers.
type Conf struct {
	Servers []netip.Addr
	// Search holds the domains to add to a short name.
	Search []string
	// Ndots is the number of dots from which a name is asked as it is.
	Ndots int
	// Timeout is the time for an answer in seconds, and Attempts the number
	// of the attempts. Each is 0 when the file does not give it.
	Timeout, Attempts int
}

// ReadConf returns the servers of the system. On Windows the host names them,
// and elsewhere the file /etc/resolv.conf of the file system of hail. A
// missing file gives no server, as for the programs.
func ReadConf(inv *applet.Invocation) (*Conf, error) {
	return ReadConfFile(inv, ConfPath)
}

// ReadConfFile is [ReadConf] with the file name in place of [ConfPath].
func ReadConfFile(inv *applet.Invocation, name string) (*Conf, error) {
	if ns := inv.Host.NameServers; ns != nil && name == ConfPath {
		addrs, err := ns.NameServers()
		if err != nil {
			return nil, fmt.Errorf("finding the servers of the system: %w", err)
		}
		return &Conf{Servers: addrs, Ndots: 1}, nil
	}
	f, err := inv.Open(name)
	if err != nil {
		return &Conf{Ndots: 1}, nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxConf))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return parseConf(string(b))
}

// parseConf reads the text of resolv.conf.
func parseConf(text string) (*Conf, error) {
	// BIND and ldns use at most this many servers.
	const maxServers = 8
	c := &Conf{Ndots: 1}
	for line := range strings.Lines(text) {
		if i := strings.IndexAny(line, "#;"); i >= 0 {
			// A comment takes the rest of the line, but "127.0.0.1#53" is
			// an address that is not right.
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				line = line[:i]
			}
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "nameserver":
			a, err := netip.ParseAddr(f[1])
			if err != nil {
				return nil, ErrConf
			}
			if len(c.Servers) < maxServers {
				c.Servers = append(c.Servers, a)
			}
		case "domain":
			c.Search = f[1:2]
		case "search":
			c.Search = f[1:]
		case "options":
			for _, o := range f[1:] {
				name, value, _ := strings.Cut(o, ":")
				n, err := strconv.Atoi(value)
				if err != nil || n < 0 {
					continue
				}
				switch name {
				case "ndots":
					c.Ndots = min(n, 15)
				case "timeout":
					c.Timeout = min(n, 30)
				case "attempts":
					c.Attempts = min(n, 5)
				}
			}
		}
	}
	return c, nil
}
