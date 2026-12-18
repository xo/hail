// Package ip is the applet ip, which follows ip of iproute2 7.3.0 (D47,
// D51), with the objects link, address, route, neighbor and rule. The
// names ipaddr, iplink, ipneigh, iproute and iprule of BusyBox run ip with
// one object. It reads and changes the network through the part
// NetConfig of [applet.Host], which speaks rtnetlink on Linux. On macOS
// and the BSD systems, NetConfig reads the routing socket, so ip shows
// links, addresses, routes and neighbors there, and changes nothing. No
// code of iproute2 is in it.
package ip

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// The applets of the family of ip.
var (
	Ip      = &applet.Command{Name: "ip", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result { return run(ctx, inv, "") }}
	Ipaddr  = &applet.Command{Name: "ipaddr", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result { return run(ctx, inv, "address") }}
	Iplink  = &applet.Command{Name: "iplink", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result { return run(ctx, inv, "link") }}
	Ipneigh = &applet.Command{Name: "ipneigh", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result { return run(ctx, inv, "neighbor") }}
	Iproute = &applet.Command{Name: "iproute", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result { return run(ctx, inv, "route") }}
	Iprule  = &applet.Command{Name: "iprule", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result { return run(ctx, inv, "rule") }}
)

// options holds the global options of ip.
type options struct {
	family  int
	stats   int
	details bool
	oneline bool
	brief   bool
	json    bool
	pretty  bool
	// color is the choice of -color, or colorDefault without it.
	color colorChoice
}

// colorChoice is a choice of -color.
type colorChoice int

// The choices of -color. Without the option, ip colors only on a terminal,
// and not when NO_COLOR is set, as ip of iproute2 7.3.0 does on Arch
// Linux. -color=auto colors on a terminal even when NO_COLOR is set.
const (
	colorDefault colorChoice = iota
	colorAlways
	colorAuto
	colorNever
)

// colorOption returns the choice of the option opt, when opt is -color
// with or without a value.
func colorOption(opt string) (colorChoice, bool) {
	name, v, _ := strings.Cut(opt, "=")
	if !matches(name, "-color") {
		return 0, false
	}
	switch v {
	case "", "always":
		return colorAlways, true
	case "auto":
		return colorAuto, true
	case "never":
		return colorNever, true
	}
	return 0, false
}

// cmd is one run of ip.
type cmd struct {
	ctx context.Context
	inv *applet.Invocation
	o   options
	nc  applet.NetConfig
	w   *bufio.Writer
	// links holds the links, once a command has read them.
	links []applet.Link
	// netns holds the names of the namespaces of the network by their
	// identifiers, once a link needs them.
	netns map[int32]string
}

// exitError ends ip with a status, after its message.
type exitError struct {
	status int
}

func (e *exitError) Error() string {
	return fmt.Sprintf("exit status %d", e.status)
}

// fail writes the message of format and args, with a newline, to the
// standard error, and returns the error that ends ip with status.
func (c *cmd) fail(status int, format string, args ...any) error {
	_, _ = fmt.Fprintf(c.inv.Stderr, format+"\n", args...)
	return &exitError{status: status}
}

// incomplete is the error of an argument that lacks its value.
func (c *cmd) incomplete() error {
	return c.fail(255, `Command line is not complete. Try option "help"`)
}

// garbage is the error of an argument that a command does not take.
func (c *cmd) garbage(key, arg string) error {
	return c.fail(255, `Error: either "%s" is duplicate, or "%s" is garbage.`, key, arg)
}

// invalid is the error of the value arg of the argument what.
func (c *cmd) invalid(what, arg string) error {
	return c.fail(255, `Error: argument "%s" is wrong: %s`, arg, what)
}

// netError is the error of the kernel for a change.
func (c *cmd) netError(err error) error {
	if errors.Is(err, errors.ErrUnsupported) {
		return c.fail(255, "Cannot open netlink socket: %s", "Operation not supported")
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return c.fail(2, "RTNETLINK answers: %s", applet.ErrorText(errno))
	}
	return c.fail(2, "RTNETLINK answers: %v", err)
}

// dumpError is the error of a dump that failed.
func (c *cmd) dumpError(err error) error {
	if errors.Is(err, errors.ErrUnsupported) {
		return c.fail(1, "Cannot open netlink socket: %s", "Operation not supported")
	}
	return c.fail(1, "Dump terminated: %s", applet.ErrorText(err))
}

// run runs ip, or the name of BusyBox for the object object.
func run(ctx context.Context, inv *applet.Invocation, object string) applet.Result {
	c := &cmd{ctx: ctx, inv: inv, nc: inv.NetConfigOf(), w: bufio.NewWriterSize(inv.Stdout, 32*1024)}
	err := c.main(object, inv.Args[1:])
	if ferr := c.w.Flush(); ferr != nil && err == nil {
		return inv.WriteError(ferr)
	}
	var ee *exitError
	switch {
	case err == nil:
		return applet.Exit(0)
	case errors.As(err, &ee):
		return applet.Exit(ee.status)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return applet.Canceled(ctx)
	}
	return inv.WriteError(err)
}

// main reads the global options and runs the object.
func (c *cmd) main(object string, args []string) error {
	for len(args) > 0 && len(args[0]) > 1 && args[0][0] == '-' {
		opt := args[0]
		if strings.HasPrefix(opt, "--") {
			opt = opt[1:]
		}
		args = args[1:]
		// value returns the value of an option that takes one.
		value := func(what string) (string, error) {
			if len(args) == 0 {
				return "", c.fail(255, `Error: argument "%s" is required`, what)
			}
			v := args[0]
			args = args[1:]
			return v, nil
		}
		switch {
		case matches(opt, "-loops"):
			if _, err := value("loop count"); err != nil {
				return err
			}
		case matches(opt, "-family"):
			v, err := value("family type")
			if err != nil {
				return err
			}
			switch v {
			case "inet":
				c.o.family = afInet
			case "inet6":
				c.o.family = afInet6
			case "link":
				c.o.family = afPacket
			case "help":
				return c.usage()
			default:
				return c.invalid("invalid protocol family", v)
			}
		case opt == "-4":
			c.o.family = afInet
		case opt == "-6":
			c.o.family = afInet6
		case opt == "-0":
			c.o.family = afPacket
		case opt == "-M", opt == "-B":
			return c.fail(255, `Option "%s" is not supported by hail.`, opt)
		case matches(opt, "-human"), matches(opt, "-human-readable"), matches(opt, "-iec"):
			// Sizes in -s are the same in this version.
		case matches(opt, "-stats"), matches(opt, "-statistics"):
			c.o.stats++
		case matches(opt, "-details"):
			c.o.details = true
		case matches(opt, "-resolve"), matches(opt, "-timestamp"), matches(opt, "-tshort"), matches(opt, "-force"):
		case matches(opt, "-oneline"):
			c.o.oneline = true
		case matches(opt, "-Version"):
			c.inv.WriteVersion()
			return nil
		case matches(opt, "-batch"):
			if _, err := value("batch file"); err != nil {
				return err
			}
			return c.fail(255, `Option "-batch" is not supported by hail.`)
		case matches(opt, "-rcvbuf"):
			if _, err := value("rcvbuf size"); err != nil {
				return err
			}
		case isColorOption(opt):
			c.o.color, _ = colorOption(opt)
		case matches(opt, "-help"):
			return c.usage()
		case matches(opt, "-netns"):
			v := "(null)"
			if len(args) > 0 {
				v = args[0]
			}
			return c.fail(255, `Cannot open network namespace "%s": %s`, v, "Operation not supported")
		case matches(opt, "-Numeric"), matches(opt, "-all"), matches(opt, "-echo"):
		case matches(opt, "-json"):
			c.o.json = true
		case matches(opt, "-pretty"):
			c.o.pretty = true
		case matches(opt, "-brief"):
			c.o.brief = true
		default:
			return c.fail(255, `Option "%s" is unknown, try "ip -help".`, opt)
		}
	}
	if object != "" {
		return c.object(object, args)
	}
	if len(args) == 0 {
		return c.usage()
	}
	return c.object(args[0], args[1:])
}

// isColorOption reports whether opt is -color with or without a value.
func isColorOption(opt string) bool {
	_, ok := colorOption(opt)
	return ok
}

// usage writes the usage of ip and returns the status 255.
func (c *cmd) usage() error {
	return c.fail(255, "Usage: ip [ OPTIONS ] OBJECT { COMMAND | help }\n"+
		"where  OBJECT := { address | link | neighbor | route | rule }\n"+
		"       OPTIONS := { -V[ersion] | -s[tatistics] | -d[etails] | -o[neline] |\n"+
		"                    -br[ief] | -j[son] | -p[retty] | -4 | -6 | -0 |\n"+
		"                    -f[amily] { inet | inet6 | link } }\n"+
		"hail holds these objects of ip. See the manual of iproute2 for the rest.")
}

// objects are the objects of ip in the order in which ip matches an
// abbreviation. ok is false for an object that hail does not hold.
var objects = []struct {
	name string
	ok   bool
}{
	{"address", true}, {"addrlabel", false}, {"maddress", false},
	{"route", true}, {"rule", true}, {"neighbor", true}, {"neighbour", true},
	{"ntable", false}, {"ntbl", false}, {"link", true}, {"l2tp", false},
	{"fou", false}, {"ila", false}, {"macsec", false}, {"tunnel", false},
	{"tuntap", false}, {"tap", false}, {"token", false},
	{"tcpmetrics", false}, {"tcp_metrics", false}, {"monitor", false},
	{"xfrm", false}, {"mroute", false}, {"mrule", false}, {"netns", false},
	{"netconf", false}, {"vrf", false}, {"sr", false}, {"nexthop", false},
	{"mptcp", false}, {"ioam", false}, {"stats", false}, {"help", true},
}

// object runs the object name with the arguments args.
func (c *cmd) object(name string, args []string) error {
	for _, ob := range objects {
		if !matches(name, ob.name) {
			continue
		}
		if !ob.ok {
			return c.fail(1, `Object "%s" is not supported by hail.`, ob.name)
		}
		switch ob.name {
		case "address":
			return c.address(args)
		case "route":
			return c.route(args)
		case "rule":
			return c.rule(args)
		case "neighbor", "neighbour":
			return c.neigh(args)
		case "link":
			return c.link(args)
		}
		return c.usage()
	}
	return c.fail(1, `Object "%s" is unknown, try "ip help".`, name)
}

// unknownCommand is the error of a command that the object does not
// have.
func (c *cmd) unknownCommand(name, object string) error {
	return c.fail(255, `Command "%s" is unknown, try "ip %s help".`, name, object)
}

// objectUsage writes the usage of an object and returns the status 255.
func (c *cmd) objectUsage(object, text string) error {
	return c.fail(255, "Usage: ip %s %s\nhail holds these commands of ip %s.", object, text, object)
}

// newOut returns the writer of the records of a command.
func (c *cmd) newOut() *out {
	o := newOut(c.w, c.o.json, c.o.pretty, c.o.oneline)
	if c.colors() {
		o.colors = &darkColors
		if lightBackground(c.inv.Env.Get("COLORFGBG")) {
			o.colors = &lightColors
		}
	}
	return o
}

// colors reports whether ip writes colors. It never does for JSON.
func (c *cmd) colors() bool {
	switch {
	case c.o.json || c.o.color == colorNever:
		return false
	case c.o.color == colorAlways:
		return true
	case c.o.color == colorDefault && c.inv.Env.Get("NO_COLOR") != "":
		return false
	}
	return c.inv.IsTerminal(1)
}

// lightBackground reports whether the variable COLORFGBG names a light
// background. Its last field, after a semicolon, is the color of the
// background. ip counts 0 to 6 and 8 as dark, and counts the background as
// dark when the variable names none.
func lightBackground(v string) bool {
	i := strings.LastIndexByte(v, ';')
	if i < 0 {
		return false
	}
	bg := v[i+1:]
	return !(len(bg) == 1 && (bg[0] >= '0' && bg[0] <= '6' || bg[0] == '8'))
}

// readLinks returns the links, and reads them once.
func (c *cmd) readLinks() ([]applet.Link, error) {
	if c.links != nil {
		return c.links, nil
	}
	objs, err := c.nc.Dump(applet.NetLinks, 0)
	if err != nil {
		return nil, c.dumpError(err)
	}
	c.links = objs.Links
	if c.links == nil {
		c.links = []applet.Link{}
	}
	return c.links, nil
}

// linkByName returns the link named name.
func (c *cmd) linkByName(name string) (*applet.Link, bool) {
	for i := range c.links {
		if c.links[i].Name == name {
			return &c.links[i], true
		}
		for _, alt := range c.links[i].AltNames {
			if alt == name {
				return &c.links[i], true
			}
		}
	}
	return nil, false
}

// linkName returns the name of the link with the index index, or ifN.
func (c *cmd) linkName(index int) string {
	for i := range c.links {
		if c.links[i].Index == index {
			return c.links[i].Name
		}
	}
	return fmt.Sprintf("if%d", index)
}

// device finds the link name for the argument of dev, after reading the
// links.
func (c *cmd) device(name string) (*applet.Link, error) {
	if _, err := c.readLinks(); err != nil {
		return nil, err
	}
	if l, ok := c.linkByName(name); ok {
		return l, nil
	}
	return nil, c.fail(1, `Cannot find device "%s"`, name)
}

// check returns the error of ctx, so that a long listing stops.
func (c *cmd) check() error {
	return c.ctx.Err()
}
