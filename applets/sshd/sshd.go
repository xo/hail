// Package sshd is the applet sshd, which follows sshd of OpenSSH 10.6p2
// (D51). It serves sessions, subsystems and forwardings over the protocol of
// golang.org/x/crypto/ssh, to the user that runs it and to no other user,
// because no applet changes the user of a process (D47, D56).
//
// Only a key of authorized_keys lets a user in. Every failure gives the
// client the same answer, and the attempts, the time and the number of
// connections before a login are limited. root cannot log in unless
// PermitRootLogin says so. The log holds no key, no password and no value of
// a variable.
package sshd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshconf"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

// SSHD is the applet sshd.
var SSHD = &applet.Command{Name: "sshd", Run: run}

// optstring is the string of getopt of sshd. A letter before ':' takes a
// value.
const optstring = "46C:DE:GTVb:c:def:g:h:ik:o:p:qrtu:"

// lacking holds the flags that the applet does not have.
const lacking = "CGTci"

// usageText is the usage of sshd 10.6p2.
const usageText = `usage: sshd [-46DdeGiqTtV] [-C connection_spec] [-c host_cert_file]
            [-E log_file] [-f config_file] [-g login_grace_time]
            [-h host_key_file] [-o option] [-p port] [-u len]
`

// The files that sshd reads when no flag names others.
const defaultConfig = "/etc/ssh/sshd_config"

var defaultHostKeys = []string{
	"/etc/ssh/ssh_host_rsa_key", "/etc/ssh/ssh_host_ecdsa_key", "/etc/ssh/ssh_host_ed25519_key",
}

// options holds what the flags ask for.
type options struct {
	config  string
	logFile string
	hostKey []string
	ports   []string
	family  string
	grace   string
	stay    bool // -D
	debug   int
	stderr  bool
	test    bool
	quiet   bool
}

// run runs sshd.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	f := &file{inv: inv}
	o := options{config: defaultConfig}
	if res, done := o.parse(inv, f); done {
		return res
	}
	fail := func(err error) applet.Result {
		status := statusError
		var ce *configError
		var pe *fs.PathError
		switch {
		case errors.As(err, &ce):
			status = ce.status
			fmt.Fprintf(inv.Stderr, "%s\r\n", ce.text)
		case errors.As(err, &pe):
			fmt.Fprintf(inv.Stderr, "%s: %s\n", o.config, applet.ErrorText(err))
		default:
			fmt.Fprintf(inv.Stderr, "%s\r\n", err)
		}
		return applet.Exit(status)
	}
	if o.config != "none" {
		if err := f.read(o.config, nil, 0); err != nil {
			return fail(err)
		}
	}
	s, err := newServer(inv, f, &o)
	if err != nil {
		return fail(err)
	}
	if o.logFile != "" {
		w, err := inv.OpenFile(o.logFile, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, 0o600)
		if err != nil {
			fmt.Fprintf(inv.Stderr, "Couldn't open logfile %s: %s\n", o.logFile, applet.ErrorText(err))
			return applet.Exit(statusError)
		}
		defer w.Close()
		s.log.out = w
	}
	if !s.loadHostKeys(&o) {
		fmt.Fprint(inv.Stderr, "sshd: no hostkeys available -- exiting.\r\n")
		return applet.Exit(statusError)
	}
	if o.test {
		return applet.Exit(0)
	}
	if !o.stay && o.debug == 0 {
		return detach(ctx, inv)
	}
	for _, n := range f.notices {
		s.logf(levelInfo, "%s", n)
	}
	wctx, stop := s.watch(ctx)
	defer stop()
	if err := s.serve(wctx, o.debug > 0); err != nil {
		return applet.Exit(statusConfig)
	}
	var sig exitSignal
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case !errors.As(context.Cause(wctx), &sig):
		return applet.Exit(0)
	}
	return sig.result()
}

// detach starts sshd again as a process of its own, in a new session, and
// returns while it goes on. An applet cannot leave the process of the
// shell, so this needs the path of hail.
func detach(ctx context.Context, inv *applet.Invocation) applet.Result {
	r, ok := inv.Runner.(applet.AttrRunner)
	if inv.Hail() == "" || !ok {
		fmt.Fprint(inv.Stderr, "sshd: this binary cannot go to the background: give -D\r\n")
		return applet.Exit(statusError)
	}
	child := *inv
	null, err := inv.OpenFile("/dev/null", vfs.O_RDWR, 0)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "/dev/null: %s\r\n", applet.ErrorText(err))
		return applet.Exit(statusError)
	}
	defer null.Close()
	child.Stdin, child.Stdout, child.Stderr = null, null, null
	argv := append([]string{inv.Hail(), "--applet=sshd", "-D"}, inv.Args[1:]...)
	attr := ownSession()
	attr.Fork, attr.Detach, attr.Arg0 = true, true, "hail"
	res, err := r.RunAttr(ctx, &child, argv, attr)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "%s: %s\r\n", inv.Hail(), applet.ErrorText(err))
		return applet.Exit(statusError)
	}
	return res
}

// parse reads the command line as getopt of BSD does. done is true when the
// applet ends with res.
func (o *options) parse(inv *applet.Invocation, f *file) (res applet.Result, done bool) {
	usage := func() (applet.Result, bool) {
		writeVersion(inv)
		_, _ = io.WriteString(inv.Stderr, usageText)
		return applet.Exit(statusError), true
	}
	args := inv.Args[1:]
	i := 0
	for ; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if len(a) < 2 || a[0] != '-' {
			break
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			k := strings.IndexByte(optstring, c)
			if k < 0 || c == ':' {
				fmt.Fprintf(inv.Stderr, "unknown option -- %c\r\n", c)
				return usage()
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
					fmt.Fprintf(inv.Stderr, "option requires an argument -- %c\r\n", c)
					return usage()
				}
				j = len(a)
			}
			if res, done := o.flag(inv, f, c, val); done {
				return res, true
			}
		}
	}
	if i < len(args) {
		fmt.Fprintf(inv.Stderr, "Extra argument %s.\n", args[i])
		return applet.Exit(statusError), true
	}
	return applet.Result{}, false
}

// writeVersion writes the version to the standard error, as -V does.
func writeVersion(inv *applet.Invocation) {
	child := *inv
	child.Stdout = inv.Stderr
	child.WriteVersion()
}

// flag acts on the flag c with the value val.
func (o *options) flag(inv *applet.Invocation, f *file, c byte, val string) (applet.Result, bool) {
	fail := func(format string, args ...any) (applet.Result, bool) {
		fmt.Fprintf(inv.Stderr, format+"\n", args...)
		return applet.Exit(statusError), true
	}
	if strings.IndexByte(lacking, c) >= 0 {
		return fail("the flag -%c is not supported by the applet sshd of hail", c)
	}
	switch c {
	case '4':
		o.family = "4"
	case '6':
		o.family = "6"
	case 'D':
		o.stay = true
	case 'E':
		o.logFile = val
	case 'V':
		writeVersion(inv)
		return applet.Exit(0), true
	case 'd':
		o.debug++
	case 'e':
		o.stderr = true
	case 'f':
		o.config = val
	case 'g':
		if _, ok := sshconf.ParseTime(val); !ok {
			return fail("Invalid login grace time.")
		}
		o.grace = val
	case 'h':
		o.hostKey = append(o.hostKey, val)
	case 'o':
		if err := f.option(val); err != nil {
			status := statusError
			var ce *configError
			if errors.As(err, &ce) {
				status = ce.status
			}
			fmt.Fprintf(inv.Stderr, "%s\r\n", err)
			return applet.Exit(status), true
		}
	case 'p':
		if _, ok := sshconf.ParsePort(val); !ok {
			return fail("Bad port number.")
		}
		o.ports = append(o.ports, val)
	case 'q':
		o.quiet = true
	case 't':
		o.test = true
	}
	// -b, -k, -r and -u are of old releases or of parts that the applet
	// does not have, and OpenSSH ignores most of them too.
	return applet.Result{}, false
}

// loadHostKeys reads the private keys of the host, and reports whether one
// is there. A key that other users can read is refused.
func (s *server) loadHostKeys(o *options) bool {
	files := append(append([]string{}, o.hostKey...), s.base.all["hostkey"]...)
	explicit := len(files) > 0
	if !explicit {
		files = defaultHostKeys
	}
	for _, p := range files {
		if strings.EqualFold(p, "none") {
			continue
		}
		p = s.inv.Abs(p)
		data, err := sshconf.ReadPrivate(s.inv, p, -1)
		var signer ssh.Signer
		if err == nil {
			if signer, err = sshconf.ParsePrivate(data, nil); err != nil {
				s.report("Unable to load host key \"%s\": invalid format", p)
			}
			clear(data)
		}
		if err != nil {
			var me *sshconf.ModeError
			if errors.As(err, &me) {
				s.report("%s", strings.TrimSuffix(me.Warning(), "\n"))
				s.report("Unable to load host key \"%s\": bad permissions", p)
			}
			if explicit || !errors.Is(err, fs.ErrNotExist) {
				s.report("Unable to load host key: %s", p)
			}
			continue
		}
		s.keys = append(s.keys, signer)
	}
	return len(s.keys) > 0
}

// report writes a line about the start of the server to the standard error.
func (s *server) report(format string, args ...any) {
	fmt.Fprintf(s.inv.Stderr, "%s\r\n", strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", "\r\n"))
}
