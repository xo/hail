// Package sshagent is the applet ssh-agent, which follows ssh-agent of
// OpenSSH 10.6p2 (D47, D51). It holds private keys in memory and signs with
// them for the clients that reach its socket. The keys and the messages of
// the protocol are in the package applets/internal/sshkey.
//
// ssh-agent goes on in the background after it prints the name of its
// socket. A program in Go cannot fork, so the applet starts its own program
// again, with [applet.Invocation.Self], and a first argument that only the
// applet itself gives. That process makes the socket with a umask that
// leaves it to the user, and tells the first process its number and the
// path of the socket.
//
// It has no keys of a FIDO device, no PKCS #11 and no constraints on the
// destination. It refuses a key that comes with such a constraint.
package sshagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/applets/internal/sshkey"
)

// SshAgent is the applet ssh-agent.
var SshAgent = &applet.Command{Name: "ssh-agent", Run: run}

// optstring holds the flags of ssh-agent. A letter before ':' takes a
// value.
const optstring = "cDdksTuUVA:E:a:O:P:t:"

// roleOption is the first argument of the process that serves the keys. Its
// value is "fg" for a process that prints what -D prints, or "bg:PID" for
// one that goes on in the background. A PID other than 0 is a process whose
// end ends the agent.
const roleOption = "--hail-agent="

// The names of the variables that tell a client where the agent is.
const (
	varSocket = "SSH_AUTH_SOCK"
	varPID    = "SSH_AGENT_PID"
)

// options holds the flags of one run of ssh-agent.
type options struct {
	csh, sh    bool
	kill       bool
	stale      int
	debug      bool
	foreground bool
	keepStale  bool
	at, spec   string
	tmp        bool
	hash       sshkey.Hash
	life       int64
	command    []string
	// role is the value of roleOption, or "".
	role string
}

// errUsage is the error of flags that do not go together.
var errUsage = errors.New("usage")

// errStatus ends the run with a status, after the message.
type errStatus int

func (e errStatus) Error() string { return "status " + strconv.Itoa(int(e)) }

// errSocket is the text of the error of a socket that the agent cannot make.
type errSocket string

func (e errSocket) Error() string { return string(e) }

// writeUsage writes the lines of usage of ssh-agent 10.6p2.
func writeUsage(w io.Writer) {
	_, _ = io.WriteString(w, `usage: ssh-agent [-c | -s] [-DdU] [-T | -A directory | -a bind_address]
                 [-E fingerprint_hash] [-O option]
                 [-P allowed_providers] [-t life]
       ssh-agent [-U] [-T | -A directory | -a bind_address]
                 [-E fingerprint_hash] [-O option]
                 [-P allowed_providers] [-t life] command [arg ...]
       ssh-agent [-c | -s] -k
       ssh-agent -u
       ssh-agent -V
`)
}

// writeHelp writes the help of the applet to w.
func writeHelp(w io.Writer) {
	_, _ = io.WriteString(w, `Usage: ssh-agent [FLAG]... [COMMAND [ARGUMENT]...]
Hold private keys in memory and sign with them for ssh. ssh-agent goes on in
the background and prints the commands that tell a shell where it is, so run
it as: eval "$(ssh-agent)". With COMMAND, it runs COMMAND, which finds the
agent in its environment, and the agent ends after COMMAND ends.

  -s             print commands for sh
  -c             print commands for csh
  -k             end the agent that SSH_AGENT_PID names
  -t TIME        drop each key after TIME, such as 1h30m, unless ssh-add
                 gives another time
  -a PATH        make the socket at PATH
  -T             make the socket in a new folder in /tmp
  -A SPEC        make the socket in the folder of SPEC: user:FOLDER, or
                 shared:FOLDER for a new folder in FOLDER
  -D             do not go on in the background
  -d             the same as -D, and say more
  -u             remove the sockets of agents that ended, and nothing else
  -U             do not remove such sockets at the start
  -E HASH        the hash of fingerprints: sha256 (the default) or md5
  -O OPTION      taken and not used
  -P PATTERNS    taken and not used
  -V             show the version
      --help     show this help
      --version  show the version

The signal SIGUSR1 drops all keys. This ssh-agent is an applet of hail. It
has no keys of a FIDO device and no PKCS #11.
`)
}

// run runs ssh-agent.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if len(inv.Args) == 2 {
		switch inv.Args[1] {
		case "--help":
			writeHelp(inv.Stdout)
			return applet.Exit(0)
		case "--version":
			inv.WriteVersion()
			return applet.Exit(0)
		}
	}
	log := &sshkey.Log{W: inv.Stderr}
	o, err := parse(inv, log)
	if err == nil {
		var res applet.Result
		if res, err = start(ctx, inv, o, log); err == nil {
			return res
		}
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	var st errStatus
	var es errSocket
	switch {
	case errors.As(err, &es):
		log.Errorf("%s", es)
		if o.at == "" {
			log.Errorf("main: Couldn't prepare agent socket")
			return applet.Exit(255)
		}
	case errors.As(err, &st):
		return applet.Exit(int(st))
	case errors.Is(err, errUsage):
		writeUsage(inv.Stderr)
	default:
		log.Errorf("%s", errorText(err))
	}
	return applet.Exit(1)
}

// parse reads the flags.
func parse(inv *applet.Invocation, log *sshkey.Log) (*options, error) {
	o := &options{hash: sshkey.SHA256}
	args := inv.Args[1:]
	if len(args) > 0 {
		if v, ok := strings.CutPrefix(args[0], roleOption); ok {
			o.role, args = v, args[1:]
		}
	}
	g := &sshkey.Getopt{Spec: optstring, Args: args, Log: log}
	for {
		c, v, ok := g.Next()
		if !ok {
			break
		}
		if err := o.set(inv, c, v, log); err != nil {
			return nil, err
		}
	}
	o.command = g.Args
	if len(o.command) > 0 && (o.csh || o.kill || o.sh || o.debug || o.foreground || o.stale > 0) {
		return nil, errUsage
	}
	places := 0
	for _, on := range []bool{o.at != "", o.spec != "", o.tmp} {
		if on {
			places++
		}
	}
	if places > 1 {
		return nil, errUsage
	}
	switch {
	case o.tmp:
		o.spec = sharedDir
	case places == 0:
		o.spec = userDir
	}
	if len(o.command) == 0 && !o.sh && strings.HasSuffix(inv.Env.Get("SHELL"), "csh") {
		o.csh = true
	}
	return o, nil
}

// set acts on the flag c with the value v.
func (o *options) set(inv *applet.Invocation, c byte, v string, log *sshkey.Log) error {
	switch c {
	case 'E':
		h, ok := sshkey.ParseHash(v)
		if !ok {
			log.Errorf("Invalid hash algorithm \"%s\"", v)
			return errStatus(255)
		}
		o.hash = h
	case 'c':
		o.csh = true
	case 's':
		o.sh = true
	case 'k':
		o.kill = true
	case 'O':
		if v != "no-restrict-websafe" && v != "allow-remote-pkcs11" && !strings.HasPrefix(v, "websafe-allow=") {
			log.Errorf("Unknown -O option")
			return errStatus(255)
		}
	case 'P':
	case 'd', 'D':
		if o.debug || o.foreground {
			return errUsage
		}
		o.debug, o.foreground = c == 'd', true
	case 'a':
		o.at = v
	case 'A':
		o.spec = v
	case 'T':
		o.tmp = true
	case 't':
		n, ok := sshkey.ParseDuration(v)
		if !ok {
			_, _ = io.WriteString(inv.Stderr, "Invalid lifetime\n")
			return errUsage
		}
		o.life = n
	case 'u':
		o.stale++
	case 'U':
		o.keepStale = true
	case 'V':
		w := *inv
		w.Stdout = inv.Stderr
		w.WriteVersion()
		return errStatus(0)
	default:
		return errUsage
	}
	if o.csh && o.sh {
		return errUsage
	}
	return nil
}

// args returns the flags of the process that serves the keys, with its
// socket at the path at, or in the folder of o.spec when at is "".
func (o *options) args(at string) []string {
	a := []string{"-E", string(o.hash), "-t", strconv.FormatInt(o.life, 10)}
	if o.keepStale {
		a = append(a, "-U")
	}
	if o.csh {
		a = append(a, "-c")
	} else {
		a = append(a, "-s")
	}
	if at != "" {
		return append(a, "-a", at)
	}
	return append(a, "-A", o.spec)
}

// start does what the flags ask for.
func start(ctx context.Context, inv *applet.Invocation, o *options, log *sshkey.Log) (applet.Result, error) {
	switch {
	case o.role != "":
		return serve(ctx, inv, o, log)
	case o.kill:
		return kill(inv, o)
	case o.stale > 0:
		removeStale(ctx, inv, o.spec, o.stale > 1, log)
		_, err := io.WriteString(inv.Stdout, "Deleted stale agent sockets in ~/user:.ssh/agent\n")
		return applet.Exit(0), err
	case o.foreground:
		return foreground(ctx, inv, o, log)
	}
	return background(ctx, inv, o, log)
}

// kill ends the agent that SSH_AGENT_PID names, for -k.
func kill(inv *applet.Invocation, o *options) (applet.Result, error) {
	v, ok := inv.Env.Lookup(varPID)
	if !ok {
		_, _ = fmt.Fprintf(inv.Stderr, "%s not set, cannot kill agent\n", varPID)
		return applet.Exit(1), nil
	}
	n, err := strconv.ParseInt(strings.TrimLeft(v, " \t\n\v\f\r"), 10, 64)
	bad := ""
	switch {
	case errors.Is(err, strconv.ErrRange) && n > 0 || err == nil && n > math.MaxInt32:
		bad = "too large"
	case errors.Is(err, strconv.ErrRange) || err == nil && n < 2:
		bad = "too small"
	case err != nil:
		bad = "invalid"
	}
	if bad != "" {
		_, _ = fmt.Fprintf(inv.Stderr, "%s=\"%s\", which is not a good PID: %s\n", varPID, v, bad)
		return applet.Exit(1), nil
	}
	if err := inv.Host.Signals.Kill(int(n), syscall.SIGTERM); err != nil {
		_, _ = fmt.Fprintf(inv.Stderr, "kill: %s\n", applet.ErrorText(applet.Unwrap(err)))
		return applet.Exit(1), nil
	}
	word := "unset"
	if o.csh {
		word = "unsetenv"
	}
	_, err = fmt.Fprintf(inv.Stdout, "%s %s;\n%s %s;\necho Agent pid %d killed;\n", word, varSocket, word, varPID, n)
	return applet.Exit(0), err
}

// setting returns the command of a shell that sets the variable name.
func (o *options) setting(name, value string) string {
	if o.csh {
		return "setenv " + name + " " + quote(value) + ";\n"
	}
	return name + "=" + quote(value) + "; export " + name + ";\n"
}

// quote quotes s as argv_assemble of OpenSSH does.
func quote(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `'`, `\'`, `"`, `\"`).Replace(s)
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

// private returns a copy of inv whose umask leaves a new file to the user
// alone.
func private(inv *applet.Invocation) *applet.Invocation {
	p := *inv
	p.Umask = 0o77
	return &p
}

// foreground serves the keys and does not go on in the background, for -D
// and -d. The process of the agent must have a umask that leaves the socket
// to the user and must be the agent alone, for the signals and for the
// number that it prints. So a process with another umask, and an applet in
// the shell, start the program again.
func foreground(ctx context.Context, inv *applet.Invocation, o *options, log *sshkey.Log) (applet.Result, error) {
	run, ok := inv.Runner.(applet.AttrRunner)
	if !ok || len(inv.Self) == 0 || inv.Whole && inv.Umask&0o77 == 0o77 {
		return serve(ctx, inv, o, log)
	}
	argv := append([]string{}, inv.Self...)
	argv = append(append(argv, roleOption+"fg"), o.args(o.at)...)
	if o.debug {
		argv = append(argv, "-d")
	} else {
		argv = append(argv, "-D")
	}
	return run.RunAttr(ctx, private(inv), argv, applet.ProcAttr{Replace: inv.Whole})
}

// report reads what the process in the background says about itself: a
// line with its number and the length of the path of its socket, and the
// path. The number 0 comes with an error in place of the path.
type report struct {
	buf  []byte
	pid  int
	text string
	done chan struct{}
}

// maxReport is the length of the longest report.
const maxReport = 64 * 1024

// Write takes a part of the report.
func (r *report) Write(p []byte) (int, error) {
	select {
	case <-r.done:
		return len(p), nil
	default:
	}
	if len(r.buf)+len(p) > maxReport {
		return 0, io.ErrShortWrite
	}
	r.buf = append(r.buf, p...)
	head, rest, ok := strings.Cut(string(r.buf), "\n")
	if !ok {
		return len(p), nil
	}
	a, b, _ := strings.Cut(head, " ")
	pid, err := strconv.Atoi(a)
	if err != nil {
		return 0, fmt.Errorf("reading the number of the agent: %w", err)
	}
	n, err := strconv.Atoi(b)
	if err != nil {
		return 0, fmt.Errorf("reading the socket of the agent: %w", err)
	}
	if len(rest) >= n {
		r.pid, r.text = pid, rest
		close(r.done)
	}
	return len(p), nil
}

// launch starts the agent in the background and returns its number and the
// path of its socket. The agent ends after the process parent, unless it is
// 0.
func launch(ctx context.Context, inv *applet.Invocation, o *options, parent int) (int, string, error) {
	run, ok := inv.Runner.(applet.AttrRunner)
	if !ok || len(inv.Self) == 0 {
		return 0, "", errors.New("this system cannot run ssh-agent in the background, use the flag -D")
	}
	r := &report{done: make(chan struct{})}
	child := private(inv)
	child.Stdin, child.Stdout, child.Stderr, child.Dir = nil, r, nil, "/"
	at := o.at
	if at != "" {
		at = inv.Abs(at) // the agent leaves the working directory
	}
	argv := append([]string{}, inv.Self...)
	argv = append(append(argv, roleOption+"bg:"+strconv.Itoa(parent)), o.args(at)...)
	// The agent goes on after ctx. Only an end before its report stops it.
	rctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var runErr error
	ended := make(chan struct{})
	applet.Go(func() {
		defer close(ended)
		defer cancel()
		_, runErr = run.RunAttr(rctx, child, argv, applet.ProcAttr{Setsid: true})
	})
	select {
	case <-r.done:
	case <-ctx.Done():
		cancel()
		<-ended
		return 0, "", context.Cause(ctx)
	case <-ended:
		select {
		case <-r.done:
		default:
			if runErr != nil {
				return 0, "", fmt.Errorf("starting the agent: %w", runErr)
			}
			return 0, "", errors.New("the agent ended at its start")
		}
	}
	if r.pid == 0 {
		return 0, "", errSocket(strings.Replace(r.text, at, o.at, 1))
	}
	return r.pid, r.text, nil
}

// background starts the agent in the background. Without a command, it
// prints where the agent is. A command replaces this process, as in
// ssh-agent, so that it keeps the number, the terminal and the signals.
func background(ctx context.Context, inv *applet.Invocation, o *options, log *sshkey.Log) (applet.Result, error) {
	parent := 0
	if len(o.command) > 0 {
		parent = inv.PID()
	}
	pid, p, err := launch(ctx, inv, o, parent)
	if err != nil {
		return applet.Result{}, err
	}
	if o.at != "" {
		p = o.at
	}
	num := strconv.Itoa(pid)
	if len(o.command) == 0 {
		_, err := io.WriteString(inv.Stdout, o.setting(varSocket, p)+o.setting(varPID, num)+"echo Agent pid "+num+";\n")
		return applet.Exit(0), err
	}
	child := *inv
	child.Env = sshkey.SetEnv(sshkey.SetEnv(inv.Env, varSocket, p), varPID, num)
	var res applet.Result
	if run, ok := inv.Runner.(applet.AttrRunner); ok && inv.Whole {
		res, err = run.RunAttr(ctx, &child, o.command, applet.ProcAttr{Replace: true})
	} else {
		res, err = inv.Runner.Run(ctx, &child, o.command)
	}
	// The command did not start, or it ended and did not replace this
	// process.
	if kerr := inv.Host.Signals.Kill(pid, syscall.SIGTERM); kerr != nil {
		log.Verbosef("kill: %s", sshkey.ErrorText(kerr))
	}
	if err != nil {
		_, _ = fmt.Fprintf(inv.Stderr, "%s: %s\n", o.command[0], applet.ErrorText(applet.Unwrap(err)))
		return applet.Exit(1), nil
	}
	return res, nil
}

// exitSignal is the cause of the end of an agent that a signal ends.
type exitSignal syscall.Signal

func (e exitSignal) Error() string {
	return "exiting on signal " + strconv.Itoa(int(e))
}

// errParent is the cause of the end of an agent whose command ended.
var errParent = errors.New("the command of the agent ended")

// serve makes the socket, says where it is, and serves the keys until a
// signal ends the agent. As in ssh-agent, the status is then 2.
func serve(ctx context.Context, inv *applet.Invocation, o *options, log *sshkey.Log) (applet.Result, error) {
	inv = private(inv)
	inv.GuardMemory()
	if o.debug {
		log.Verbose = 1
	}
	parent, bg := strings.CutPrefix(o.role, "bg:")
	usr1, _ := signame.Parse("USR1")
	sigs := []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, applet.SIGHUP, applet.SIGPIPE}
	if usr1 != 0 {
		sigs = append(sigs, usr1)
	}
	ch, stopSignals := inv.WatchSignals(sigs...)
	defer stopSignals()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	if o.at == "" && !o.keepStale {
		removeStale(ctx, inv, o.spec, false, log)
	}
	l, err := listen(ctx, inv, o.at, o.spec)
	if bg {
		text, pid := "", inv.PID()
		if err != nil {
			text, pid = errorText(err), 0
		} else {
			text = l.path
		}
		_, _ = fmt.Fprintf(inv.Stdout, "%d %d\n%s", pid, len(text), text)
		if c, ok := inv.Stdout.(io.Closer); ok {
			_ = c.Close()
		}
		if err != nil {
			return applet.Exit(1), nil
		}
	}
	if err != nil {
		return applet.Result{}, errSocket(errorText(err))
	}
	defer l.remove(log)
	if !bg {
		p := l.path
		if o.at != "" {
			p = o.at
		}
		if _, err := fmt.Fprintf(inv.Stdout, "%secho Agent pid %d;\n", o.setting(varSocket, p), inv.PID()); err != nil {
			return applet.Result{}, fmt.Errorf("write: %w", err)
		}
	}
	s := &server{inv: inv, log: log, hash: o.hash, lifetime: time.Duration(o.life) * time.Second}
	if n, err := strconv.Atoi(parent); err == nil && n > 0 {
		applet.Go(func() { watchParent(ctx, inv, n, cancel) })
	}
	applet.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case sig := <-ch:
				switch n, _ := sig.(syscall.Signal); {
				case n == applet.SIGPIPE, n == syscall.SIGINT && bg:
				case n == usr1:
					log.Infof("signal %d received; removing all keys", int(n))
					s.mu.Lock()
					s.dropAll()
					s.mu.Unlock()
				default:
					cancel(exitSignal(n))
				}
			}
		}
	})
	err = s.serve(ctx, l)
	var es exitSignal
	switch {
	case errors.As(err, &es):
		log.Infof("%s", es)
		return applet.Exit(2), nil
	case errors.Is(err, errParent):
		return applet.Exit(2), nil
	case errors.Is(err, errProtocol):
		log.Errorf("process_lock_agent: parse: %s", sshkey.ErrFormat)
		return applet.Exit(255), nil
	}
	return applet.Result{}, err
}

// watchParent ends the agent when the process pid is gone. It looks every
// ten seconds, as ssh-agent does.
func watchParent(ctx context.Context, inv *applet.Invocation, pid int, cancel context.CancelCauseFunc) {
	for inv.Sleep(ctx, 10*time.Second) == nil {
		if err := inv.Host.Signals.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			cancel(errParent)
			return
		}
	}
}
