//go:build !tinygo && !js && !wasip1 && !386 && !arm && !mips && !mipsle

package perl

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	goperl "github.com/goccy/go-perl"
	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/guests/internal/host"
)

// commandsProgram is a routine that replaces the operators of Perl that start a
// program, on Windows: system, exec, the backquotes and an open of a pipe.
// go-perl v0.4.0 starts a program with the path and the directory that Perl
// gives, and Windows does not know those of the shell, such as /c/x. So the
// operators start hail, which changes the directory and executes the program
// (W247). hail::command finds the program and gives the command line.
//
// Perl compiles a call of an operator to a call of its replacement in
// CORE::GLOBAL, so the routine runs before the program. A program that names the
// operator of the core, as CORE::system does, does not get the replacement, and
// neither does a program name in ARGV that ends in "|". An operator with a block, as
// in system { $file } @args, is a syntax error, because Perl has no form of it for
// a replacement.
//
// The arguments are the path of hail from the root of its volume, the process ID
// and that of the parent, and three values for each variable of the environment
// that hail changed: its name, its value here, and the one that a program gets, or
// undef for none.
//
// go-perl gives the interpreter the process ID 42. The routine sets $$ to that of
// the process, and lets kill and getppid know it. kill also reaches the
// processes that the program did not start, through hail::kill.
const commandsProgram = `sub {
    package hail;
    no warnings;
    my ($hail, $pid, $ppid, @env) = @_;
    my %env;
    while (my ($name, @values) = splice @env, 0, 3) { $env{$name} = \@values }
    my $self = $$;

    # with calls start with the command line that runs the words, in a directory
    # that Windows knows by the same name. "/" is the root of the drive.
    my $with = sub {
        my ($start, @words) = @_;
        require Cwd;
        my $dir = Cwd::getcwd();
        my ($error, @command) = hail::command(map { "$_" } $dir, $ENV{PATH}, $ENV{PATHEXT}, @words);
        if ($error) {
            require Errno;
            $! = Errno->can($error)->();
            return;
        }
        my @names = grep { defined $ENV{$_} && $ENV{$_} eq $env{$_}[0] } keys %env;
        local @ENV{@names} = map { $env{$_}[1] } @names;
        delete @ENV{grep { !defined $env{$_}[1] } @names};
        CORE::chdir("/") or return;
        my $result = $start->(@command);
        my $errno = $! + 0;
        CORE::chdir($dir);
        $! = $errno;
        return $result;
    };

    my $open = sub {
        my ($mode, @words) = @_;
        my $handle;
        return $with->(sub { CORE::open($handle, $mode, $hail, @_) }, @words) ? $handle : undef;
    };

    *CORE::GLOBAL::system = sub {
        my $status = $with->(sub { CORE::system { $hail } "hail", @_ }, @_);
        return defined $status ? $status : ($? = -1);
    };

    *CORE::GLOBAL::exec = sub {
        $with->(sub { CORE::exec { $hail } "hail", @_ }, @_);
        return !1;
    };

    *CORE::GLOBAL::readpipe = sub {
        my $layers = ((caller(0))[10] || {})->{"open<"};
        my $handle = $open->("-|" . (defined $layers ? $layers : ""), @_ ? $_[0] : $_);
        if (!$handle) {
            $? = -1;
            return;
        }
        my @lines = wantarray ? readline($handle) : do { local $/; scalar readline($handle) };
        close $handle;
        return wantarray ? @lines : defined $lines[0] ? $lines[0] : "";
    };

    *CORE::GLOBAL::open = sub (*;$@) {
        if (defined $_[0] && !ref $_[0] && ref \$_[0] ne "GLOB") {
            # A bare name comes as a string, which "use strict" refuses, and
            # belongs to the package of the caller.
            my $name = shift;
            $name = caller() . "::$name" if $name !~ /::|'/ && $name !~ /^(?:STD(?:IN|OUT|ERR)|ARGV|ARGVOUT|ENV|INC)$/;
            unshift @_, \*{$name};
        }
        goto &CORE::open if @_ < 2 || ref $_[1] || index($_[1], "|") < 0;
        my ($mode, $layers, @words) = $_[1];
        if (@_ > 2) {
            goto &CORE::open if $mode !~ /^\s*(-\||\|-)\s*(:.*)?$/s || @_ == 3 && $_[2] eq "-";
            ($mode, $layers, @words) = ($1, $2, @_[2 .. $#_]);
        } else {
            goto &CORE::open if $mode !~ /^\s*(\|)\s*(.*?)\s*$/s && $mode !~ /^\s*(.*?)\s*(\|)\s*$/s;
            ($mode, @words) = $1 eq "|" ? ("|-", $2) : ("-|", $1);
            goto &CORE::open if $words[0] eq "-" || $words[0] eq "";
        }
        if (!defined $layers) {
            $layers = ((caller(0))[10] || {})->{$mode eq "-|" ? "open<" : "open>"};
        }
        $mode .= $layers if defined $layers;
        my $handle = \$_[0];
        return $with->(sub { CORE::open($$handle, $mode, $hail, @_) }, @words);
    };

    *CORE::GLOBAL::getppid = sub () {
        my $parent = CORE::getppid();
        return $parent == $self ? $pid : $parent == 1 ? $ppid : $parent;
    };

    my $ends = ` + endSignals + `;
    *CORE::GLOBAL::kill = sub (@) {
        my ($signal, @pids) = @_;
        my $count = 0;
        for my $p (@pids) {
            if (CORE::kill($signal, $p == $pid ? $self : $p)) {
                $count++;
            } elsif ($signal =~ $ends && CORE::kill(0, $p)) {
                # A program that Perl started. Windows has only a way to end it.
                $count += CORE::kill("KILL", $p);
            } elsif ($p > 0 && $p != $pid && $signal !~ /^-/) {
                my ($error) = hail::kill("$signal", int $p);
                $count++ if !$error;
                $! = Errno->can($error)->() if $error && require Errno;
            }
        }
        return $count;
    };

    $$ = $pid;
    return;
}`

// shellMeta holds the characters that make Perl give a command line to the
// shell.
const shellMeta = "$&*(){}[]'\";\\|?<>~`\n"

// setUpCommands runs commandsProgram in the interpreter p. A standalone binary
// (D95) without a hail on PATH starts no program, and system then gives ENOSYS
// as before.
func setUpCommands(ctx context.Context, p *goperl.Perl, inv *applet.Invocation) error {
	hail := host.Shell(inv)
	if hail == "" {
		return nil
	}
	if err := p.Bind("hail::command", func(args []goperl.Value) ([]goperl.Value, error) {
		words, err := texts(args, 4)
		if err != nil {
			return nil, err
		}
		command, err := findCommand(inv, words[0], words[1], words[2], words[3:])
		if err != nil {
			return []goperl.Value{goperl.ValueOf(errnoName(err))}, nil
		}
		values := []goperl.Value{goperl.ValueOf("")}
		for _, word := range command {
			values = append(values, goperl.ValueOf(word))
		}
		return values, nil
	}); err != nil {
		return err
	}
	if err := bindKill(p, inv); err != nil {
		return err
	}
	root := filepath.VolumeName(hail)
	args := []goperl.Value{
		goperl.ValueOf(filepath.ToSlash(hail[len(root):])),
		goperl.ValueOf(int64(os.Getpid())), goperl.ValueOf(int64(os.Getppid())),
	}
	for _, v := range host.NativeEnv(inv) {
		args = append(args, goperl.ValueOf(v.Name), goperl.ValueOf(v.Shell), goperl.ValueOf(v.Native))
	}
	if _, ok := inv.Env.Lookup("TZ"); !ok {
		args = append(args, goperl.ValueOf("TZ"), goperl.ValueOf(zoneOf(inv)), goperl.Undef())
	}
	return call(ctx, p, commandsProgram, args...)
}

// endSignals is a pattern of Perl for the signals that end a program by default.
const endSignals = `qr/^(?:SIG)?(?:HUP|INT|QUIT|ABRT|USR1|USR2|PIPE|ALRM|TERM|1|2|3|6|10|12|13|14|15)$/`

// killProgram is a routine that replaces the operator kill on the BSD systems,
// where the one of go-perl v0.4.0 can only end a program that Perl started. hail
// sends the signal to every other process.
const killProgram = `sub {
    no warnings;
    my $ends = ` + endSignals + `;
    *CORE::GLOBAL::kill = sub (@) {
        my ($signal, @pids) = @_;
        my $count = 0;
        for my $p (@pids) {
            if (CORE::kill($signal, $p)) {
                $count++;
            } elsif ($signal =~ $ends && CORE::kill(0, $p)) {
                $count += CORE::kill("KILL", $p);
            } elsif ($p > 0 && $signal !~ /^-/) {
                my ($error) = hail::kill("$signal", int $p);
                $count++ if !$error;
                $! = Errno->can($error)->() if $error && require Errno;
            }
        }
        return $count;
    };
    return;
}`

// setUpKill runs killProgram in the interpreter p.
func setUpKill(ctx context.Context, p *goperl.Perl, inv *applet.Invocation) error {
	if err := bindKill(p, inv); err != nil {
		return err
	}
	return call(ctx, p, killProgram)
}

// bindKill gives the interpreter p the routine hail::kill, which sends a signal
// to a process and returns the name of the error, or "".
func bindKill(p *goperl.Perl, inv *applet.Invocation) error {
	return p.Bind("hail::kill", func(args []goperl.Value) ([]goperl.Value, error) {
		words, err := texts(args, 2)
		if err != nil {
			return nil, err
		}
		if err := killProcess(inv, words[0], words[1]); err != nil {
			return []goperl.Value{goperl.ValueOf(errnoName(err))}, nil
		}
		return []goperl.Value{goperl.ValueOf("")}, nil
	})
}

// texts returns the arguments of a call from Perl, of which there are at least
// least.
func texts(args []goperl.Value, least int) ([]string, error) {
	if len(args) < least {
		return nil, errors.New("too few arguments")
	}
	words := make([]string, len(args))
	for i, arg := range args {
		s, err := goperl.As[goperl.ScalarValue](arg)
		if err != nil {
			return nil, err
		}
		words[i] = s.String()
	}
	return words, nil
}

// killProcess sends the signal, a name or a number of Linux, to the process of the
// host with the ID pid.
func killProcess(inv *applet.Invocation, signal, pid string) error {
	id, err := strconv.Atoi(pid)
	if err != nil {
		return syscall.EINVAL
	}
	sig, ok := syscall.Signal(0), true
	if n, err := strconv.Atoi(signal); err != nil {
		sig, ok = signame.Parse(signal)
	} else if n != 0 {
		sig, ok = hostSignal(n)
	}
	if !ok {
		return syscall.EINVAL
	}
	if inv.Host.Signals == nil {
		return syscall.EPERM
	}
	return inv.Host.Signals.Kill(id, sig)
}

// findCommand returns the arguments of hail that run the command words of a
// program in the directory dir, with the values pathVar and exts of PATH and
// PATHEXT. As in Perl, one word is a command line. It goes to the shell when it
// holds a character that only the shell knows.
func findCommand(inv *applet.Invocation, dir, pathVar, exts string, words []string) ([]string, error) {
	if len(words) == 1 {
		line := strings.TrimSpace(words[0])
		name, _, assigns := strings.Cut(line, "=")
		switch fields := strings.Fields(line); {
		case len(fields) == 0:
			return nil, syscall.ENOENT
		case strings.ContainsAny(line, shellMeta), fields[0] == "exec", assigns && isName(name):
			words = []string{"/bin/sh", "-c", line}
		default:
			words = fields
		}
	}
	dir = host.Dir(dir)
	prog := words[0]
	switch prog {
	case "/bin/sh", "/bin/bash", "/usr/bin/sh", "/usr/bin/bash":
	default:
		in := *inv
		in.Dir = dir
		in.Env = []string{"PATH=" + pathVar, "PATHEXT=" + exts}
		found, err := in.LookPath(prog)
		base := path.Base(prog)
		switch {
		case err == nil:
			prog = found
		case base == "sh", base == "bash", slices.Contains(applet.KnownNames(), base):
			prog = base
		default:
			return nil, err
		}
	}
	return append([]string{"-c", host.RunScript, "hail", dir, words[0], prog}, words[1:]...), nil
}

// isName reports whether s is the name of a variable of the shell.
func isName(s string) bool {
	for i, c := range []byte(s) {
		if c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return s != ""
}

// errnoName returns the name of the error number of err in the module Errno.
// The numbers of the interpreter are not those of the host.
func errnoName(err error) string {
	switch {
	case errors.Is(err, syscall.EPERM):
		return "EPERM"
	case errors.Is(err, syscall.EACCES):
		return "EACCES"
	case errors.Is(err, syscall.ESRCH):
		return "ESRCH"
	case errors.Is(err, syscall.EINVAL), errors.Is(err, errors.ErrUnsupported):
		return "EINVAL"
	}
	return "ENOENT"
}
