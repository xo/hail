//go:build !unix || wasip2

package interp

// This file names the signals of POSIX where the system has no table of
// its own, for trap and kill.

// signalTable returns the signals of POSIX, with the numbers that Unix
// systems give them.
func signalTable() []signalEntry {
	return []signalEntry{
		{1, "SIGHUP"}, {2, "SIGINT"}, {3, "SIGQUIT"}, {4, "SIGILL"},
		{5, "SIGTRAP"}, {6, "SIGABRT"}, {8, "SIGFPE"}, {9, "SIGKILL"},
		{10, "SIGUSR1"}, {11, "SIGSEGV"}, {12, "SIGUSR2"}, {13, "SIGPIPE"},
		{14, "SIGALRM"}, {15, "SIGTERM"},
	}
}
