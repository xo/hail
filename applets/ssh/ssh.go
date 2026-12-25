// Package ssh is the applet ssh, which follows ssh of OpenSSH 10.6p2 (D47,
// D51). It runs a command or a shell on another host, and forwards
// connections, over the protocol of golang.org/x/crypto/ssh.
//
// The key of a server is always checked. A key that changed is refused with
// every value of StrictHostKeyChecking, where OpenSSH only warns for "no".
// A password or a passphrase never goes to the log.
package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/applets/internal/sshrun"
	"github.com/xo/hail/vfs"
)

// Ssh is the applet ssh.
var Ssh = &applet.Command{Name: "ssh", Run: run}

// optstring is the string of getopt of ssh. A letter before ':' takes a
// value.
const optstring = "1246ab:c:e:fgi:kl:m:no:p:qstvxAB:CD:E:F:GI:J:KL:MNO:P:Q:R:S:TVw:W:XYyZ"

// lacking holds the flags that the applet does not have. It ends with a
// message that names the flag, so that a script does not go on with a wrong
// result.
const lacking = "BfIKMOwyZ"

// statusError is the status of every error of ssh itself.
const statusError = 255

// minRSA is the shortest RSA key that ssh takes, in bits, as in OpenSSH.
const minRSA = 1024

// hostWindows is true on Windows, whose files have no modes of Unix.
const hostWindows = runtime.GOOS == "windows"

// options holds what the flags ask for and no keyword of ssh_config holds.
type options struct {
	file      string
	command   []string
	subsystem bool
	noSession bool
	stdio     *sshconf.Endpoint
	tty       int
	noTTY     bool
	show      bool
	verbose   int
	quiet     bool
	logFile   string
	host      string
	local     []sshconf.Forward
	remote    []sshconf.Forward
}

// usageText is the usage of ssh 10.6p2.
const usageText = `usage: ssh [-46AaCfGgKkMNnqsTtVvXxYyZ] [-B bind_interface] [-b bind_address]
           [-c cipher_spec] [-D [bind_address:]port] [-E log_file]
           [-e escape_char] [-F configfile] [-I pkcs11] [-i identity_file]
           [-J destination] [-L address] [-l login_name] [-m mac_spec]
           [-O ctl_cmd] [-o option] [-P tag] [-p port] [-R address]
           [-S ctl_path] [-W host:port] [-w local_tun[:remote_tun]]
           destination [command [argument ...]]
       ssh [-Q query_option]
`

// run runs ssh.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	conf, err := newConfig(inv, "")
	if err != nil {
		fmt.Fprintln(inv.Stderr, err)
		return applet.Exit(statusError)
	}
	var o options
	if res, done := o.parse(ctx, inv, conf); done {
		return res
	}
	fail := func(err error) applet.Result {
		fmt.Fprintf(inv.Stderr, "%s\r\n", err)
		return applet.Exit(statusError)
	}
	if err := conf.readFiles(ctx, o.file); err != nil {
		return fail(err)
	}
	c, err := newClient(inv, conf)
	if err != nil {
		return fail(err)
	}
	c.setLevel(&o)
	if o.logFile != "" {
		f, err := inv.OpenFile(o.logFile, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, 0o600)
		if err != nil {
			fmt.Fprintf(inv.Stderr, "Couldn't open logfile %s: %s\n", o.logFile, applet.ErrorText(err))
			return applet.Exit(1)
		}
		defer f.Close()
		c.log = f
	}
	c.debugf("hail %s, applet ssh", applet.Version())
	if conf.yes("clearallforwardings", false) {
		conf.local, conf.remote = nil, nil
	}
	if o.show {
		return c.show()
	}
	st := c.run(ctx, &o)
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(st)
}

// usage writes the usage of ssh, and returns the status of an error.
func usage(inv *applet.Invocation) (applet.Result, bool) {
	_, _ = io.WriteString(inv.Stderr, usageText)
	return applet.Exit(statusError), true
}

// parse reads the command line. done is true when the applet ends with res.
// Options can stand before and after the host, and the command starts at the
// first word after them.
func (o *options) parse(ctx context.Context, inv *applet.Invocation, conf *config) (res applet.Result, done bool) {
	args := inv.Args[1:]
	for {
		rest, res, done := o.flags(ctx, inv, conf, args)
		if done {
			return res, true
		}
		if o.host != "" || len(rest) == 0 {
			o.command = rest
			break
		}
		if res, done := o.destination(inv, conf, rest[0]); done {
			return res, true
		}
		args = rest[1:]
	}
	if o.host == "" {
		return usage(inv)
	}
	conf.host = o.host
	conf.local, conf.remote = o.local, o.remote
	if !validHost(o.host) {
		fmt.Fprint(inv.Stderr, "hostname contains invalid characters\r\n")
		return applet.Exit(statusError), true
	}
	// The user of the command line can come from another program, so a
	// character that a shell can read in a command of the configuration is
	// refused (CVE-2026-106583).
	if !validUser(conf.get("user", "")) {
		fmt.Fprint(inv.Stderr, "remote username contains invalid characters\r\n")
		return applet.Exit(statusError), true
	}
	if o.subsystem && len(o.command) == 0 {
		fmt.Fprintln(inv.Stderr, "You must specify a subsystem to invoke.")
		return usage(inv)
	}
	return applet.Result{}, false
}

// destination reads the destination: "host", "user@host" or an address that
// starts with "ssh://".
func (o *options) destination(inv *applet.Invocation, conf *config, s string) (applet.Result, bool) {
	dest, port, ok := splitDestination(s)
	if !ok {
		return usage(inv)
	}
	if i := strings.LastIndexByte(dest, '@'); i >= 0 {
		if i == 0 {
			return usage(inv)
		}
		conf.setUser(dest[:i])
		dest = dest[i+1:]
	}
	if port != "" {
		conf.set("port", port)
	}
	o.host = dest
	return applet.Result{}, dest == ""
}

// splitDestination takes the port out of a destination of the form
// "ssh://[user@]host[:port]". Any other destination has no port.
func splitDestination(s string) (dest, port string, ok bool) {
	uri, found := strings.CutPrefix(s, "ssh://")
	if !found {
		return s, "", s != ""
	}
	user := ""
	if info, rest, found := strings.Cut(uri, "@"); found {
		info, _, _ = strings.Cut(info, ";")
		if info, ok = sshrun.URLDecode(info); !ok || info == "" {
			return "", "", false
		}
		user, uri = info+"@", rest
	}
	dest, port, ok = splitPort(strings.TrimSuffix(uri, "/"))
	if !ok || !sshrun.ValidHost(dest) && net.ParseIP(dest) == nil {
		return "", "", false
	}
	return user + dest, port, true
}

// splitPort takes the port out of "[user@]host[:port]".
func splitPort(s string) (dest, port string, ok bool) {
	user, host := "", s
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		user, host = s[:i+1], s[i+1:]
	}
	if inner, found := strings.CutPrefix(host, "["); found {
		var tail string
		host, tail, found = strings.Cut(inner, "]")
		if !found || tail != "" && tail[0] != ':' {
			return "", "", false
		}
		port = strings.TrimPrefix(tail, ":")
	} else if strings.Count(host, ":") == 1 {
		host, port, _ = strings.Cut(host, ":")
	}
	if port != "" {
		if _, ok := sshconf.ParsePort(port); !ok {
			return "", "", false
		}
	}
	return user + host, port, host != ""
}

// validHost reports whether s can be the name of a host. A name that a
// shell reads in another way is refused, because ProxyCommand can hold it.
func validHost(s string) bool {
	if strings.HasPrefix(s, "-") {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return strings.ContainsRune("'`\"$\\;&<>|(){},", r) || r <= ' ' || r == 0x7f
	})
}

// validUser reports whether s can be the name of a user, as validHost does.
func validUser(s string) bool {
	if strings.HasPrefix(s, "-") || strings.Contains(s, " -") {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return strings.ContainsRune("'`\"$\\;&<>|(){}", r) || r < ' ' || r == 0x7f
	})
}

// flags reads the flags at the start of args as getopt of BSD does: the
// first word that is not a flag ends them. It returns the words after them.
func (o *options) flags(ctx context.Context, inv *applet.Invocation, conf *config, args []string) (rest []string, res applet.Result, done bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return args[i+1:], applet.Result{}, false
		}
		if len(a) < 2 || a[0] != '-' {
			return args[i:], applet.Result{}, false
		}
		for j := 1; j < len(a); j++ {
			f := a[j]
			k := strings.IndexByte(optstring, f)
			if k < 0 || f == ':' {
				fmt.Fprintf(inv.Stderr, "unknown option -- %c\r\n", f)
				res, _ := usage(inv)
				return nil, res, true
			}
			var val string
			if k+1 < len(optstring) && optstring[k+1] == ':' {
				switch {
				case j+1 < len(a):
					val = a[j+1:]
				case i+1 < len(args):
					i++
					val = args[i]
				default:
					fmt.Fprintf(inv.Stderr, "option requires an argument -- %c\r\n", f)
					res, _ := usage(inv)
					return nil, res, true
				}
				j = len(a)
			}
			if res, done := o.flag(ctx, inv, conf, f, val); done {
				return nil, res, true
			}
		}
	}
	return nil, applet.Result{}, false
}

// flag acts on the flag f with the value val.
func (o *options) flag(ctx context.Context, inv *applet.Invocation, conf *config, f byte, val string) (applet.Result, bool) {
	// OpenSSH ends the lines of its log with "\r\n", and the others with
	// "\n".
	fail := func(format string, args ...any) (applet.Result, bool) {
		fmt.Fprintf(inv.Stderr, format+"\n", args...)
		return applet.Exit(statusError), true
	}
	if strings.IndexByte(lacking, f) >= 0 {
		return fail("the flag -%c is not supported by the applet ssh of hail", f)
	}
	forward := func(list *[]sshconf.Forward, name string, dynamic, remote bool) (applet.Result, bool) {
		fw, ok := sshconf.ParseForward(val, dynamic, remote)
		if !ok {
			return fail("Bad %s forwarding specification '%s'", name, val)
		}
		*list = append(*list, fw)
		return applet.Result{}, false
	}
	switch f {
	case '1':
		return fail("SSH protocol v.1 is no longer supported\r")
	case '2', 'C', 'S', 'k', 'x':
		// Compression, a shared connection, GSSAPI and X11 are not in the
		// applet, so each connection is its own and without them.
	case '4':
		conf.replace("addressfamily", "inet")
	case '6':
		conf.replace("addressfamily", "inet6")
	case 'A':
		conf.replace("forwardagent", "yes")
	case 'a':
		conf.replace("forwardagent", "no")
	case 'b':
		conf.replace("bindaddress", val)
	case 'c', 'm':
		key, what := "ciphers", "cipher"
		if f == 'm' {
			key, what = "macs", "mac"
		}
		if checkAlgorithms(key, val) != nil {
			return fail("Unknown %s type '%s'", what, val)
		}
		conf.replace(key, val)
	case 'D':
		return forward(&o.local, "dynamic", true, false)
	case 'E':
		o.logFile = val
	case 'e':
		if len(val) != 1 && val != "none" && (len(val) != 2 || val[0] != '^' || val[1] < '@') {
			return fail("Bad escape character '%s'.", val)
		}
	case 'F':
		o.file = val
	case 'G':
		o.show = true
	case 'g':
		conf.set("gatewayports", "yes")
	case 'i':
		p, err := conf.tilde(val)
		if err != nil {
			return fail("%s", err)
		}
		if _, err := inv.Stat(p); err != nil {
			fmt.Fprintf(inv.Stderr, "Warning: Identity file %s not accessible: %s.\n", val, applet.ErrorText(err))
			break
		}
		conf.add("identityfile", val)
		conf.add("userprovided", val)
	case 'J':
		if _, ok := conf.one["proxyjump"]; ok {
			return fail("Only a single -J option is permitted (use commas to separate multiple jump hops)\r")
		}
		if _, ok := conf.one["proxycommand"]; ok {
			return fail("Cannot specify -J with ProxyCommand\r")
		}
		if _, err := parseJump(val); err != nil {
			if !errors.Is(err, errBadJump) {
				fmt.Fprintf(inv.Stderr, "%s\r\n", err)
			}
			return fail("Invalid -J argument\r")
		}
		conf.setProxy("proxyjump", val)
	case 'L':
		return forward(&o.local, "local", false, false)
	case 'l':
		conf.setUser(val)
	case 'N':
		o.noSession, o.noTTY = true, true
	case 'n':
		conf.set("stdinnull", "yes")
	case 'o':
		// The forwardings of -o join those of -L, -R and -D.
		if err := conf.option(ctx, val); err != nil {
			return fail("%s\r", err)
		}
		o.local, o.remote = append(o.local, conf.local...), append(o.remote, conf.remote...)
		conf.local, conf.remote = nil, nil
	case 'P':
	case 'p':
		if _, ok := sshconf.ParsePort(val); !ok {
			return fail("Bad port '%s'", val)
		}
		conf.set("port", val)
	case 'Q':
		return query(inv, val)
	case 'q':
		o.quiet, o.verbose = true, 0
	case 'R':
		return forward(&o.remote, "remote", false, true)
	case 's':
		o.subsystem = true
	case 'T':
		o.noTTY, o.tty = true, 0
	case 't':
		o.noTTY = false
		o.tty++
	case 'V':
		child := *inv
		child.Stdout = inv.Stderr
		child.WriteVersion()
		return applet.Exit(0), true
	case 'v':
		o.quiet = false
		o.verbose++
	case 'W':
		e, ok := sshconf.ParseHostPort(val, false)
		if !ok {
			return fail("Bad stdio forwarding specification '%s'", val)
		}
		o.stdio = &e
		o.noTTY, o.noSession = true, true
		conf.set("exitonforwardfailure", "yes")
		conf.set("clearallforwardings", "yes")
	case 'X', 'Y':
		fmt.Fprintln(inv.Stderr, "Warning: X11 forwarding is not supported by the applet ssh of hail.")
	}
	return applet.Result{}, false
}

// queries holds the lists that -Q can print.
var queries = map[string]sshconf.AlgorithmKind{
	"cipher": sshconf.Ciphers, "ciphers": sshconf.Ciphers, "mac": sshconf.MACs, "macs": sshconf.MACs,
	"kex": sshconf.KeyExchanges, "kexalgorithms": sshconf.KeyExchanges, "key": sshconf.HostKeys,
	"hostkeyalgorithms": sshconf.HostKeys, "sig": sshconf.PublicKeys, "pubkeyacceptedalgorithms": sshconf.PublicKeys,
}

// query writes the algorithms that the applet has, for -Q.
func query(inv *applet.Invocation, what string) (applet.Result, bool) {
	k, ok := queries[strings.ToLower(what)]
	if !ok {
		fmt.Fprintf(inv.Stderr, "Unsupported query \"%s\"\n", what)
		return applet.Exit(statusError), true
	}
	names := sshconf.Algorithms(k, "+*")
	slices.Sort(names)
	for _, n := range names {
		if _, err := fmt.Fprintln(inv.Stdout, n); err != nil {
			return inv.WriteError(err), true
		}
	}
	return applet.Exit(0), true
}

// show writes the configuration that applies, for -G. It holds only the
// keywords that the applet acts on and the ones that a file or a flag gave.
func (c *client) show() applet.Result {
	var b strings.Builder
	put := func(key, v string) { fmt.Fprintf(&b, "%s %s\n", key, v) }
	put("host", c.conf.host)
	put("user", c.user)
	put("hostname", c.host)
	put("port", strconv.Itoa(c.port))
	var keys []string
	for k := range c.conf.one {
		if k != "user" && k != "hostname" && k != "port" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		put(k, c.conf.one[k])
	}
	files := c.conf.all["identityfile"]
	if files == nil {
		files = defaultIdentities
	}
	for _, f := range files {
		put("identityfile", f)
	}
	for _, k := range []string{"certificatefile", "sendenv", "setenv"} {
		for _, v := range c.conf.all[k] {
			put(k, v)
		}
	}
	for _, k := range []string{"globalknownhostsfile", "userknownhostsfile"} {
		if v := c.conf.all[k]; v != nil {
			put(k, strings.Join(v, " "))
		}
	}
	for _, fw := range c.conf.local {
		if fw.Dynamic {
			put("dynamicforward", listenText(fw))
			continue
		}
		put("localforward", listenText(fw)+" "+connectText(fw.Connect))
	}
	for _, fw := range c.conf.remote {
		if fw.Dynamic {
			put("remoteforward", listenText(fw))
			continue
		}
		put("remoteforward", listenText(fw)+" "+connectText(fw.Connect))
	}
	if _, err := io.WriteString(c.inv.Stdout, b.String()); err != nil {
		return c.inv.WriteError(err)
	}
	return applet.Exit(0)
}

// listenText and connectText give the ends of a forwarding as -G writes
// them.
func listenText(fw sshconf.Forward) string {
	switch {
	case fw.Listen.Path != "":
		return fw.Listen.Path
	case fw.HasBind:
		return "[" + fw.Listen.Host + "]:" + strconv.Itoa(fw.Listen.Port)
	}
	return strconv.Itoa(fw.Listen.Port)
}

func connectText(e sshconf.Endpoint) string {
	if e.Path != "" {
		return e.Path
	}
	return "[" + e.Host + "]:" + strconv.Itoa(e.Port)
}

// The levels of the messages of ssh.
const (
	levelQuiet = iota
	levelFatal
	levelError
	levelInfo
	levelVerbose
	levelDebug
)

// newClient returns the client of the connection that conf describes.
func newClient(inv *applet.Invocation, conf *config) (*client, error) {
	c := &client{inv: inv, conf: conf, log: inv.Stderr, level: levelInfo}
	c.host = conf.hostname()
	if !validHost(c.host) {
		return nil, errors.New("hostname contains invalid characters")
	}
	c.port, _ = sshconf.ParsePort(conf.get("port", "22"))
	c.user = conf.get("user", conf.me)
	if c.user == "" {
		return nil, errors.New("no name of a user: give -l")
	}
	if !conf.literalUser {
		user, err := conf.environ(conf.expand(c.user, conf.userTokens()))
		switch {
		case err != nil:
			return nil, err
		case user == c.user:
			// The file of the configuration gives this name, and the user
			// can write what they want there.
		case !validUser(user):
			return nil, errors.New("remote username contains invalid characters")
		}
		c.user = user
		conf.replace("user", user)
	}
	return c, nil
}

// setLevel sets the level of the log from the flags and LogLevel.
func (c *client) setLevel(o *options) {
	switch strings.ToLower(c.conf.get("loglevel", "info")) {
	case "quiet":
		c.level = levelQuiet
	case "fatal":
		c.level = levelFatal
	case "error":
		c.level = levelError
	case "verbose":
		c.level = levelVerbose
	case "debug", "debug1", "debug2", "debug3":
		c.level = levelDebug
	}
	if o.quiet {
		c.level = levelQuiet
	}
	if o.verbose > 0 {
		c.level = levelDebug
	}
}

// errorf, warnf and debugf write a line to the log when its level allows.
// No caller gives them a password or a passphrase.
func (c *client) errorf(format string, args ...any) {
	c.logf(levelError, "", format, args...)
}

func (c *client) warnf(format string, args ...any) {
	c.logf(levelInfo, "", format, args...)
}

func (c *client) debugf(format string, args ...any) {
	c.logf(levelDebug, "debug1: ", format, args...)
}

func (c *client) logf(level int, prefix, format string, args ...any) {
	if c.level < level {
		return
	}
	text := prefix + fmt.Sprintf(format, args...)
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = io.WriteString(c.log, strings.ReplaceAll(text, "\n", "\r\n")+"\r\n")
}
