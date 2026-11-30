package compat

import (
	"path"
	"strings"
)

// The maintainer decided on 2026-11-30 that a subshell of hail stays a
// goroutine on a copy of the shell state (D6), and does not become a process
// (D44). A test that passes only when a subshell, a command substitution, a
// stage of a pipeline or a job of & is a process of its own is skipped, and
// hail does not try to pass it. Each harness keeps such tests in a list of
// its own, with the reason, and counts them apart from the other skips. A
// test that fails for another reason as well stays in the run.

// ProcessSkip is a test that passes only when a subshell is a process of
// its own (D44).
type ProcessSkip struct {
	// File is the file of the test, as the report of its harness names it.
	File string
	// Name is the name of the test in File.
	Name string
	// Why says what the test needs of a process.
	Why string
}

// The reasons of the skips of D44.
const (
	// whySignalToSubshell is a test in which another process sends a
	// signal to the process of a subshell.
	whySignalToSubshell = "another process sends a signal to the process of a subshell"
	// whySignalToPPID is a test in which a program that a subshell starts
	// sends a signal to $PPID, the process of the subshell.
	whySignalToPPID = "a program that a subshell starts sends a signal to $PPID, the process of the subshell"
	// whyExecPID is a test in which the program that exec runs must have
	// the process ID of the shell, $$.
	whyExecPID = "exec must replace the process of the shell, so that $$ stays the same in the program that it runs"
	// whyJobPID is a test in which $! must be the process of the program
	// that a job of & runs.
	whyJobPID = "$! must be the process of the program that a job of & runs"
	// whyProcFD is a test that lists /proc/$$/fd or /proc/$BASHPID/fd, which
	// must show only the descriptors of the script.
	whyProcFD = "/proc/$$/fd must list only the descriptors of the script"
	// whyNoFork is a test that finds whether a subshell is a process with
	// $PPID of a program that the subshell starts.
	whyNoFork = "$PPID of a program that a subshell starts must be the process of the subshell"
	// whyGitAncestry is a test of git that lists the parents of a program
	// that a script of the build of git starts with exec.
	whyGitAncestry = "exec must replace the process of the shell, so that the shell is not a parent of the program that it runs"
)

// processOnly returns why the test name of file is in skips, or "" when it
// is not.
func processOnly(skips []ProcessSkip, file, name string) string {
	for _, s := range skips {
		if s.File == file && s.Name == name {
			return s.Why
		}
	}
	return ""
}

// processOnlyReason is the text of Entry.Skipped for a YAML case that
// processOnlyCases names, before the reason.
const processOnlyReason = "the case needs a subshell that is a process (D44): "

// processOnlyCases are the YAML cases, by file and name, that pass only when
// a subshell is a process.
var processOnlyCases = []ProcessSkip{
	{"compat/signals.yaml", "a program's signal to the shell's group reaches its subshells", whySignalToSubshell},
}

// oilsProcessOnly are the cases of the Oils spec tests, by file and name,
// that pass only when a subshell is a process.
var oilsProcessOnly = []ProcessSkip{
	{"redirect", "Redirect to file descriptor that's not open", whyProcFD},
}

// yashProcessOnly are the cases of the tests of yash, by file and name, that
// pass only when a subshell is a process. yashSignalProcessOnly gives the
// cases of the tests of signals.
var yashProcessOnly = []ProcessSkip{
	{"exec-p.tst", "55: process ID of executed process", whyExecPID},
}

// smooshProcessOnly are the tests of smoosh, by group and name, that pass
// only when a subshell is a process.
var smooshProcessOnly = []ProcessSkip{
	{"semantics", "semantics.background.pid", whyJobPID},
	{"semantics", "semantics.background.pipe.pid", whyJobPID},
	{"semantics", "semantics.traps.inherit", whySignalToPPID},
}

// modernishProcessOnly are the cases of modernish, by set and name, that
// pass only when a subshell is a process.
var modernishProcessOnly = []ProcessSkip{
	{ModernishCaps, "NONFORKSUBSH", whyNoFork},
	// modernish fails a shell that has NONFORKSUBSH and is not ksh93.
	{"@sanitychecks", "003: check for fatal bug/quirk combinations", whyNoFork},
	{"process", "007: get shell PID (subshell)", whyNoFork},
	{"process", "009: get shell PID (subshell of bg subshell)", whyNoFork},
}

// programProcessOnly are the tests of the programs of Programs, by the
// name of the program, the suite and the name of the test, that pass only
// when a subshell is a process.
var programProcessOnly = map[string][]ProcessSkip{
	"bats": {
		{"test/bats.bats", "Don't wait for disowned background jobs to finish because of open FDs (#205)", whyProcFD},
	},
	"git": {
		// The build runs git through bin-wrappers/git, a script that
		// ends in exec.
		{"t/t0213-trace2-ancestry.sh", "normal: git alias chain, 2 levels", whyGitAncestry},
		{"t/t0213-trace2-ancestry.sh", "perf: git alias chain, 2 levels", whyGitAncestry},
		{"t/t0213-trace2-ancestry.sh", "event: git alias chain, 2 levels", whyGitAncestry},
		{"t/t0213-trace2-ancestry.sh", "normal: deeper chain, 3 levels", whyGitAncestry},
		// The merge driver starts "sleep 3600 &" and writes $!, which the
		// test kills when it ends.
		{"t/t6406-merge-attr.sh", "custom merge does not lock index", whyJobPID},
		// The editor runs kill -TERM $$, with the $$ of a shell that ran
		// exec git.
		{"t/t7502-commit-porcelain.sh", "a SIGTERM should break locks", whyExecPID},
		{"t/t7600-merge.sh", "killed merge can be completed with --continue", whyExecPID},
		// The lock file holds the process of git, which must be $! of
		// the job.
		{"t/t7900-maintenance.sh", "--detach holds maintenance lock until daemonized child exits", whyJobPID},
	},
}

// YashProcessOnly returns why the case name of the test file of yash passes
// only when a subshell is a process, or "" when it does not.
//
// The tests of signals, sig*-p.tst, come from signal_action_test in
// tests/signal.sh of yash. A case whose target is the shell, in a subshell,
// a command substitution or an asynchronous list, sends the signal with
// "$TESTEE" -c 'kill -s SIG $PPID' from inside that context. Under hail,
// $PPID of that program is the process of hail, and not of the subshell,
// so the case tests what the whole shell does with the signal. Each such
// case is skipped, whether hail answers it as bash does or not.
func YashProcessOnly(file, name string) string {
	if why := processOnly(yashProcessOnly, file, name); why != "" {
		return why
	}
	if ok, _ := path.Match("sig*-p.tst", file); !ok {
		return ""
	}
	for _, context := range []string{"subshell", "cmdsub", "async"} {
		if strings.Contains(name, " shell ("+context+", other, ") {
			return whySignalToPPID
		}
	}
	return ""
}

// SmooshProcessOnly returns why the test name of the group file of smoosh
// passes only when a subshell is a process, or "" when it does not.
func SmooshProcessOnly(file, name string) string {
	return processOnly(smooshProcessOnly, file, name)
}

// ModernishProcessOnly returns why the case name of the set file of
// modernish passes only when a subshell is a process, or "" when it does
// not.
func ModernishProcessOnly(file, name string) string {
	return processOnly(modernishProcessOnly, file, name)
}

// MarkProcessOnly sets ProcessOnly of each comparison of cmps from why, which
// returns why a case passes only when a subshell is a process (D44).
func MarkProcessOnly(cmps []SuiteComparison, why func(file, name string) string) {
	for i := range cmps {
		cmps[i].ProcessOnly = why(cmps[i].File, cmps[i].Name)
	}
}
