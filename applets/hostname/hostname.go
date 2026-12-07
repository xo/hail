// Package hostname holds the applets hostname and dnsdomainname, which
// follow those of GNU inetutils (D47, D51). The name of the host comes from
// the part System of the host. The full name, the aliases and the addresses
// come from /etc/hosts, because hail reads no module of NSS and no DNS.
// Neither applet sets the name of the host (D49): a new name fails as it
// fails for a user who may not set it.
package hostname

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// The applets of this package.
var (
	Hostname      = &applet.Command{Name: "hostname", Run: runHostname}
	Dnsdomainname = &applet.Command{Name: "dnsdomainname", Run: runDnsdomainname}
)

// The things that hostname can print.
const (
	showName = iota
	showAliases
	showDomain
	showFQDN
	showAddresses
	showShort
	showNIS
)

// runHostname runs hostname.
func runHostname(_ context.Context, inv *applet.Invocation) applet.Result {
	show, set := showName, false
	file, fileSet := "", false
	pick := func(v int) func(*ox.Context) {
		return func(*ox.Context) { show, set = v, true }
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "print the name of the host",
		Operands: "[NAME]",
		Argp:     true,
		LongOptions: []string{"aliases", "domain", "file", "fqdn", "long", "ip-addresses",
			"short", "yp", "nis", "help", "usage", "version"},
		Flags: ox.Flags().
			Hook("aliases", "print the aliases of the name", pick(showAliases), ox.Short("a")).
			Hook("domain", "print the DNS domain of the name", pick(showDomain), ox.Short("d")).
			Hook("fqdn", "print the full name", pick(showFQDN), ox.Short("f"), ox.Aliases("long")).
			String("file", "set the name from FILE", ox.Short("F"), ox.Spec("FILE"), ox.BindSet(&file, &fileSet)).
			Hook("ip-addresses", "print the addresses of the name", pick(showAddresses), ox.Short("i")).
			Hook("short", "print the name up to its first dot", pick(showShort), ox.Short("s")).
			Hook("yp", "print the NIS domain", pick(showNIS), ox.Short("y"), ox.Aliases("nis")),
	})
	if !ok {
		return res
	}
	if fileSet {
		f, err := inv.Open(file)
		if err != nil {
			inv.Errorf("fopen: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
		f.Close()
		return refuse(inv)
	}
	if len(operands) > 0 && !set {
		return refuse(inv)
	}
	u, err := uname(inv)
	if err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	name := u.Nodename
	var out string
	switch show {
	case showName:
		out = name + "\n"
	case showShort:
		short, _, _ := strings.Cut(name, ".")
		out = short + "\n"
	case showNIS:
		d := u.Domainname
		if d == "" {
			d = "(none)"
		}
		out = d + "\n"
	case showFQDN:
		e := hosts(inv, name)
		out = e.canon + "\n"
	case showDomain:
		e := hosts(inv, name)
		_, d, ok := strings.Cut(e.canon, ".")
		if !ok {
			d = "(none)"
		}
		out = d + "\n"
	case showAliases:
		if e := hosts(inv, name); len(e.aliases) > 0 {
			out = strings.Join(e.aliases, " ") + "\n"
		}
	case showAddresses:
		out = strings.Join(hosts(inv, name).addrs, " ") + "\n"
	}
	if _, err := io.WriteString(inv.Stdout, out); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// runDnsdomainname runs dnsdomainname.
func runDnsdomainname(_ context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "print the DNS domain of the full name of the host",
		Argp:  true,
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(64, "Too many arguments")
	}
	u, err := uname(inv)
	if err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	_, d, _ := strings.Cut(hosts(inv, u.Nodename).canon, ".")
	if _, err := io.WriteString(inv.Stdout, d+"\n"); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// refuse fails as sethostname fails for a user who may not set the name.
func refuse(inv *applet.Invocation) applet.Result {
	inv.Errorf("sethostname: %s", applet.ErrorText(syscall.EPERM))
	return applet.Exit(1)
}

// uname returns the fields of uname(2) from the host of inv.
func uname(inv *applet.Invocation) (applet.Uname, error) {
	if inv.Host.System == nil {
		return applet.Uname{}, errors.ErrUnsupported
	}
	return inv.Host.System.Uname()
}

// entry is what /etc/hosts says about a name.
type entry struct {
	canon   string
	aliases []string
	addrs   []string
}

// maxHosts bounds what hosts reads of /etc/hosts.
const maxHosts = 1 << 20

// hosts returns what /etc/hosts says about the name name: the first name
// of its first line as the full name, the other names of that line, and
// the address of each line that holds it. A name that /etc/hosts lacks is
// its own full name.
func hosts(inv *applet.Invocation, name string) entry {
	e := entry{canon: name}
	f, err := inv.Open("/etc/hosts")
	if err != nil {
		return e
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, maxHosts))
	found := false
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, n := range fields[1:] {
			if !strings.EqualFold(n, name) {
				continue
			}
			if !found {
				found = true
				e.canon = fields[1]
				e.aliases = fields[2:]
			}
			e.addrs = append(e.addrs, fields[0])
			break
		}
	}
	return e
}
