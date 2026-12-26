//go:build (!no_applets || applet_perl) && !no_applet_perl && (unix || windows) && !tinygo && !386 && !arm && !mips && !mipsle

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// commandsProgram is a program of Perl that starts other programs in each way
// that Perl has.
const commandsProgram = `$| = 1; use strict; use warnings; no warnings 'exec';
sub show { my $n = shift; local $" = "|"; print "$n: @_\n" }
show "list", system("sh", "-c", "echo child; exit 3") >> 8, $? >> 8;
show "string", system("echo a  b"), system("echo 'x  y' | tr x z; exit 2") >> 8;
show "missing", system("no-such-program", 1), $?, $!{ENOENT} ? "ENOENT" : "$!";
show "missing string", system("no-such-program 1 2"), $?, $!{ENOENT}?1:0;
show "applet", system("printf", "%s,", "a b", "", "*", '$x', '"q"');
show "qx", ` + "`" + `echo back` + "`" + `, scalar(` + "`" + `printf 'a\nb\n'` + "`" + `);
my @l = ` + "`" + `printf 'a\nb\n'` + "`" + `; show "qx list", scalar(@l), $l[1];
my $r = ` + "`" + `(exit 4)` + "`" + `; show "qx status", $? >> 8, defined $r ? "[$r]" : "undef";
$r = ` + "`" + `no-such-program` + "`" + `; show "qx missing", $?, defined $r ? "[$r]" : "undef", $!{ENOENT}?1:0;
$_ = "echo topic"; show "readpipe", readpipe;
open(my $f, "-|", "printf", "%s\n", "one two", "3") or die $!; my @r = <$f>; show "open list", @r; show "close", close($f) ? 1 : 0, $?;
open(F, "echo bare; exit 3 |") or die $!; show "open bare", <F>; show "close", close(F) ? 1 : 0, $? >> 8;
{ package Other; open(G, "echo pkg|") or die; print <G>; close G; }
open(my $w, "|-", "tr a-z A-Z") or die $!; print $w "upper\n"; close $w;
open($w, "| cat; exit 5"); print $w "to cat\n"; close $w; show "status", $? >> 8;
show "open missing", open(my $m, "-|", "no-such-program") ? 1 : 0, $!{ENOENT}?1:0;
open(my $u, "-|:encoding(UTF-8)", "printf", '\303\251') or die; show "layer", length(<$u>); close $u;
{ use open IN => ":utf8"; open(my $u, "printf '\\303\\251' |") or die; show "use open", length(<$u>); show "qx utf8", length(` + "`" + `printf '\\303\\251'` + "`" + `); }
mkdir "sub"; chdir "sub" or die; open(my $o, ">", "f") or die; print $o "x"; close $o; show "cwd", ` + "`" + `ls` + "`" + `, -s "f";
{ local $ENV{FOO} = "bar"; show "env", ` + "`" + `echo \$FOO` + "`" + `; } chdir "..";
{ local *STDOUT; open(STDOUT, ">", "out") or die; system("echo to file"); close STDOUT; } open($f, "<", "out"); show "file", <$f>; close $f;
{ open(my $s, ">&", \*STDOUT); open(STDOUT, ">", "out2"); system("echo dup"); close STDOUT; open(STDOUT, ">&", $s); } open($f, "<", "out2"); show "dup", <$f>; close $f;
open(my $str, "<", \"in|memory|") or die; show "string handle", <$str>;
my $pid = open(my $k, "-|"); if (!$pid) { print "from child\n"; exit 0 } show "fork open", <$k>; close $k;
$pid = open($k, "-|") // die; if (!$pid) { exec "echo", "exec in child" or die } show "fork exec", <$k>; close $k;
$pid = fork; if (!$pid) { exec("(exit 6)") } waitpid($pid, 0); show "fork status", $? >> 8;
if (!($pid = fork)) { exec("no-such-program") or exit 9 } waitpid($pid, 0); show "exec missing", $? >> 8;
use IPC::Open3; use IPC::Open2; $pid = open3(my $in, my $out, undef, "/bin/sh", "-c", "cat; echo err >&2"); print $in "o3\n"; close $in; show "open3", sort <$out>; waitpid($pid, 0); show "status", $?;
$pid = open2($out, $in, "tr a b"); print $in "aaa\n"; close $in; show "open2", <$out>; waitpid($pid, 0);
$pid = open($k, "-|", "sleep 20"); show "kill", kill("TERM", $pid); close $k; show "killed", $? != 0 ? 1 : 0;
my $ppid = $$; if (!($pid = fork)) { exit(getppid() == $ppid && $$ != $ppid ? 7 : 8) } waitpid($pid, 0); show "getppid", $? >> 8;
show "alive", kill(0, $$), kill(0, getppid());
open(my $files, "<", $0) or die; show "own file", scalar(<$files>) =~ /^\$\|/ ? 1 : 0;
exec "echo", "last";
`

// perlZonesProgram prints a time in winter and one in summer in a few time zones.
const perlZonesProgram = `use POSIX;
for my $tz (undef, "Europe/Paris", "EST5EDT", "CET-1CEST,M3.5.0,M10.5.0/3") {
    if (defined $tz) { $ENV{TZ} = $tz; tzset() }
    print strftime("%F %T %Z %z", localtime($_)), "\n" for 1767268800, 1782907200;
}
`

// TestPerlCommands runs programs from perl, and compares perl with the one of the
// host where it is on PATH.
func TestPerlCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		// The programs of Git for Windows expand a "*" in an argument.
		t.Setenv("PATH", `C:\Windows\System32`)
	}
	runCases(t, []guestCase{{
		name:  "commands",
		args:  []string{"perl", "commands.pl"},
		files: map[string]string{"commands.pl": commandsProgram},
		out:   commandsOut,
		host:  true,
	}})
}

// TestPerlZones gives perl a time zone in TZ, and lets the program change it.
func TestPerlZones(t *testing.T) {
	t.Setenv("TZ", "America/New_York")
	runCases(t, []guestCase{{
		name: "zones",
		args: []string{"perl", "-e", perlZonesProgram},
		out:  perlZonesOut,
		host: true,
	}})
}

// commandsOut is what commandsProgram prints.
const commandsOut = `child
list: 3|3
a b
z  y
string: 0|2
missing: -1|-1|ENOENT
missing string: -1|-1|1
a b,,*,$x,"q",applet: 0
qx: back
|a
b

qx list: 2|b

qx status: 4|[]
qx missing: -1|undef|1
readpipe: topic

open list: one two
|3

close: 1|0
open bare: bare

close: 0|3
pkg
UPPER
to cat
status: 5
open missing: 0|1
layer: 1
use open: 1
qx utf8: 1
cwd: f
|1
env: bar

to file
file: 
dup: dup

string handle: in|memory|
fork open: from child

fork exec: exec in child

fork status: 6
exec missing: 9
open3: err
|o3

status: 0
open2: bbb

kill: 1
killed: 1
getppid: 7
alive: 1|1
own file: 1
last
`

// perlZonesOut is what perlZonesProgram prints.
const perlZonesOut = `2026-01-01 07:00:00 EST -0500
2026-07-01 08:00:00 EDT -0400
2026-01-01 13:00:00 CET +0100
2026-07-01 14:00:00 CEST +0200
2026-01-01 07:00:00 EST -0500
2026-07-01 08:00:00 EDT -0400
2026-01-01 13:00:00 CET +0100
2026-07-01 14:00:00 CEST +0200
`

// TestPerlWithoutLibrary starts perl where go-perl cannot unpack its library:
// it has no cache directory, and the temporary directory is a file. perl says
// so on the standard error, and ends with a status that is not 0.
func TestPerlWithoutLibrary(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, "")
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, file)
	}
	r := runGuest(t, filepath.Dir(file), "an apple\n", "perl", "-ne", "print if /an/")
	if r.stdout != "" || r.code() != 255 || !strings.HasPrefix(r.stderr, "perl: ") {
		t.Errorf("perl = %q, %d, stderr %q, want status 255 and a message", r.stdout, r.code(), r.stderr)
	}
}
