// Package env is the applet env, which follows env of GNU coreutils (D47,
// D51). Without a program it prints the environment. With one it runs the
// program through inv.Runner, which finds a file on PATH as GNU does, and
// never a function or a builtin of the shell (D48, D56).
//
// GNU --block-signal blocks a signal in the program. A runner has no way
// to give that, so the applet takes the flag and does not block the
// signal.
package env

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Env is the applet env.
var Env = &applet.Command{Name: "env", Run: run}

// The statuses of env.
const (
	statusFail     = 125
	statusCannot   = 126
	statusNotFound = 127
)

// options holds what the flags of env ask for.
type options struct {
	ignore, null, debug, list bool
	unset                     []string
	chdir                     string
	env0                      string
	env0Set                   bool
	arg0                      string
	arg0Set                   bool
	ignoreSig, dfltSig        []syscall.Signal
	names                     *quotestyle.Quoter
}

// run runs env.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	args, res, ok := splitArgs(inv, inv.Args)
	if !ok {
		return res
	}
	sigHook := func(list *[]syscall.Signal) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			sigs, ok := signalList(v)
			if !ok {
				inv.Errorf("%s: invalid signal", inv.Quote(v))
				return &applet.Stop{Status: statusFail, Usage: true}
			}
			*list = append(*list, sigs...)
			return nil
		}
	}
	sub := *inv
	sub.Args = args
	operands, res, ok := sub.Parse(applet.Spec{
		Usage:         "run a program in a changed environment, or print the environment",
		Operands:      "[-] [NAME=VALUE]... [COMMAND [ARG]...]",
		Status:        statusFail,
		StopAtOperand: true,
		Flags: ox.Flags().
			Bool("ignore-environment", "start with an empty environment", ox.Short("i"), ox.Bind(&o.ignore)).
			Bool("null", "end each line of output with NUL, not a newline", ox.Short("0"), ox.Bind(&o.null)).
			Array("unset", "remove the variable from the environment", ox.Short("u"), ox.Spec("NAME"), ox.Bind(&o.unset)).
			String("chdir", "change the working directory to DIR", ox.Short("C"), ox.Spec("DIR"), ox.Bind(&o.chdir)).
			String("env0-from", "take the environment from FILE, where each variable ends with NUL", ox.Spec("FILE"), ox.BindSet(&o.env0, &o.env0Set)).
			String("argv0", "give the program the name ARG as its argument 0", ox.Short("a"), ox.Spec("ARG"), ox.BindSet(&o.arg0, &o.arg0Set)).
			String("split-string", "split S into separate arguments", ox.Short("S"), ox.Spec("S")).
			Hook("block-signal", "block delivery of the signals to the program (taken, and not done)", func(*ox.Context, string) {}, ox.OptionalValue("SIG")).
			Hook("default-signal", "give the signals their default action in the program", sigHook(&o.dfltSig), ox.OptionalValue("SIG")).
			Hook("ignore-signal", "ignore the signals in the program", sigHook(&o.ignoreSig), ox.OptionalValue("SIG")).
			Bool("list-signal-handling", "list the signals that are not handled by default", ox.Bind(&o.list)).
			Var("quoting-style", "quote the names and the values in the style WORD, also when the output is not a terminal", ox.HookT, ox.Default(quotestyle.Flag(inv, &o.names)), ox.Spec("WORD")).
			Bool("debug", "print what env does", ox.Short("v"), ox.Bind(&o.debug)),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 && operands[0] == "-" {
		o.ignore = true
		operands = operands[1:]
	}
	env := applet.Environ(nil)
	if !o.ignore {
		env = append(env, inv.Env...)
	}
	if o.ignore && o.debug {
		_, _ = io.WriteString(inv.Stderr, "clearing environment\n")
	}
	if o.env0Set {
		vars, err := readEnv0(inv, o.env0)
		if err != nil {
			inv.Errorf("%v", err)
			return applet.Exit(statusFail)
		}
		if o.ignore {
			env = vars
		} else {
			for _, kv := range vars {
				env = set(env, kv)
			}
		}
	}
	for _, name := range o.unset {
		if name == "" || strings.Contains(name, "=") {
			inv.Errorf("cannot unset %s: Invalid argument", inv.Quote(name))
			return applet.Exit(statusFail)
		}
		if o.debug {
			_, _ = io.WriteString(inv.Stderr, "unsetting: "+inv.Quote(name)+"\n")
		}
		env = unset(env, name)
	}
	for len(operands) > 0 && strings.Contains(operands[0], "=") {
		kv := operands[0]
		operands = operands[1:]
		if o.debug {
			_, _ = io.WriteString(inv.Stderr, "setting:   "+inv.Quote(kv)+"\n")
		}
		env = set(env, kv)
	}
	if len(operands) == 0 {
		switch {
		case o.arg0Set:
			return inv.Usage(statusFail, "must specify command with --argv0 (-a)")
		case o.chdir != "":
			return inv.Usage(statusFail, "must specify command with --chdir (-C)")
		}
		if o.names == nil {
			o.names = quotestyle.Output(inv, o.null)
		}
		return printEnv(inv, env, o.names, o.null)
	}
	if o.null {
		return inv.Usage(statusFail, "cannot specify --null (-0) with command")
	}
	child := *inv
	child.Env = env
	if o.chdir != "" {
		fi, err := inv.Stat(o.chdir)
		if err == nil && !fi.IsDir() {
			err = syscall.ENOTDIR
		}
		if err != nil {
			inv.Errorf("cannot change directory to %s: %s", inv.QuoteAlways(o.chdir), applet.ErrorText(err))
			return applet.Exit(statusFail)
		}
		child.Dir = inv.Abs(o.chdir)
		if o.debug {
			_, _ = io.WriteString(inv.Stderr, "change dir: "+inv.Quote(o.chdir)+"\n")
		}
	}
	if res, ok := signals(inv, &o); !ok {
		return res
	}
	if o.debug {
		if o.arg0Set {
			_, _ = io.WriteString(inv.Stderr, "argv0:     "+inv.Quote(o.arg0)+"\n")
		}
		_, _ = io.WriteString(inv.Stderr, "executing: "+inv.Quote(operands[0])+"\n")
		for i, a := range operands {
			if i == 0 && o.arg0Set {
				a = o.arg0
			}
			_, _ = io.WriteString(inv.Stderr, "   arg["+strconv.Itoa(i)+"]= "+inv.Quote(a)+"\n")
		}
	}
	res = execAs(ctx, inv, &child, operands, applet.ProcAttr{Ignore: o.ignoreSig, Default: o.dfltSig, Arg0: o.arg0})
	if res.Status == statusNotFound && res.Signal == 0 && strings.ContainsAny(operands[0], " \t") {
		inv.Errorf("use -[v]S to pass options in shebang lines")
	}
	return res
}

// Exec runs the program argv through the runner of inv with the attributes
// attr, and returns how it ended, as the GNU wrappers end: 127 when no file
// of that name is found, 126 when it cannot run, and 125 when the wrapper
// cannot run any program. It is shared by the wrappers of hail.
func Exec(ctx context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) applet.Result {
	return execAs(ctx, inv, inv, argv, attr)
}

// execAs is [Exec] with the messages in the locale of the invocation say,
// because the environment of inv is that of the program.
func execAs(ctx context.Context, say, inv *applet.Invocation, argv []string, attr applet.ProcAttr) applet.Result {
	if inv.Runner == nil {
		say.Errorf("cannot run %s: this build cannot run a program", say.Quote(argv[0]))
		return applet.Exit(statusCannot)
	}
	var res applet.Result
	var err error
	if ar, ok := inv.Runner.(applet.AttrRunner); ok {
		res, err = ar.RunAttr(ctx, inv, argv, attr)
	} else if len(attr.Ignore) > 0 || len(attr.Default) > 0 || attr.NewGroup || attr.Setsid || attr.Signals != nil || attr.Arg0 != "" {
		say.Errorf("cannot give the attributes of the process to %s", say.Quote(argv[0]))
		return applet.Exit(statusFail)
	} else {
		res, err = inv.Runner.Run(ctx, inv, argv)
	}
	if err == nil {
		return res
	}
	say.Errorf("%s: %s", say.Quote(argv[0]), applet.ErrorText(err))
	if errors.Is(err, fs.ErrNotExist) {
		return applet.Exit(statusNotFound)
	}
	return applet.Exit(statusCannot)
}

// readEnv0 reads the variables of the file name, or of the standard input
// for "-". Each variable ends with NUL.
func readEnv0(inv *applet.Invocation, name string) (applet.Environ, error) {
	r := io.Reader(inv.Stdin)
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %s", inv.QuoteAlways(name), applet.ErrorText(err))
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(r)
	switch {
	case err != nil:
		return nil, fmt.Errorf("cannot read %s: %s", inv.QuoteAlways(name), applet.ErrorText(err))
	case len(data) == 0:
		return nil, nil
	case data[len(data)-1] != 0:
		return nil, fmt.Errorf("%s: file must end with a NUL byte", inv.QuoteFile(name))
	}
	return strings.Split(string(data[:len(data)-1]), "\x00"), nil
}

// set returns env with kv in the place of the first variable of its name, or
// at the end, as putenv of glibc does. Text without "=" goes to the end.
func set(env applet.Environ, kv string) applet.Environ {
	if name, _, ok := strings.Cut(kv, "="); ok {
		for i, old := range env {
			if strings.HasPrefix(old, name+"=") {
				env[i] = kv
				return env
			}
		}
	}
	return append(env, kv)
}

// unset returns env without the variable name.
func unset(env applet.Environ, name string) applet.Environ {
	out := env[:0:0]
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != name {
			out = append(out, kv)
		}
	}
	return out
}

// printEnv writes the environment env, one variable on each line, in the
// quoting style of q.
func printEnv(inv *applet.Invocation, env applet.Environ, q *quotestyle.Quoter, null bool) applet.Result {
	out := bufio.NewWriter(inv.Stdout)
	end := byte('\n')
	if null {
		end = 0
	}
	for _, kv := range env {
		out.WriteString(q.Variable(kv))
		out.WriteByte(end)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// signalList reads a list of signals split by commas. An empty list is
// every signal.
func signalList(v string) ([]syscall.Signal, bool) {
	if v == "" {
		return signame.All(), true
	}
	var sigs []syscall.Signal
	for _, s := range strings.Split(v, ",") {
		sig, ok := signame.Parse(s)
		if !ok || sig == 0 || int(sig) > 64 {
			return nil, false
		}
		sigs = append(sigs, sig)
	}
	return sigs, true
}

// signals checks the signals of --ignore-signal and --default-signal, and
// writes them with -v and --list-signal-handling, as GNU env does.
func signals(inv *applet.Invocation, o *options) (applet.Result, bool) {
	action := make(map[syscall.Signal]string)
	for _, sig := range o.dfltSig {
		action[sig] = "DEFAULT"
	}
	for _, sig := range o.ignoreSig {
		action[sig] = "IGNORE"
	}
	for n := 1; n <= 64; n++ {
		sig := syscall.Signal(n)
		act, ok := action[sig]
		if !ok {
			continue
		}
		if name := signame.Name(sig); name == "KILL" || name == "STOP" {
			inv.Errorf("failed to set signal action for signal %d: Invalid argument", n)
			return applet.Exit(statusFail), false
		}
		if o.debug {
			_, _ = fmt.Fprintf(inv.Stderr, "Reset signal %s (%d) to %s\n", signame.Name(sig), n, act)
		}
	}
	if o.debug {
		for n := 1; n <= 64; n++ {
			if act, ok := action[syscall.Signal(n)]; ok && act == "DEFAULT" {
				_, _ = fmt.Fprintf(inv.Stderr, "signal %s (%d) mask set to UNBLOCK\n", signame.Name(syscall.Signal(n)), n)
			}
		}
	}
	if o.list {
		for n := 1; n <= 64; n++ {
			if act, ok := action[syscall.Signal(n)]; ok && act == "IGNORE" {
				_, _ = fmt.Fprintf(inv.Stderr, "%-10s (%2d): IGNORE\n", signame.Name(syscall.Signal(n)), n)
			}
		}
	}
	return applet.Result{}, true
}
