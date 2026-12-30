package main

// Analyzer checks the applets of hail.
var Analyzer = newAnalyzer(hail)

// hail is the policy of hail. Its exceptions are the one place that
// allows a use that breaks a rule. Add an exception only with a reason,
// and name the files, so that a new file keeps every rule.
//
// The package applet is the boundary of D49. It builds the invocation, and
// its files of the system are the parts of Host that hail hands to an
// applet and that a test replaces. Those files make the calls that an
// applet never makes, so each one has an exception for the rules that it
// needs and no more. The other files of applet, such as applet.go,
// flags.go, message.go and quote.go, run on the goroutine of an applet
// and keep every rule.
var hail = &policy{
	scope: []string{
		"github.com/xo/hail/applet/...",
		"github.com/xo/hail/applets/...",
		"github.com/xo/hail/cmd/...",
	},
	skip: map[string]string{
		"github.com/xo/hail/applet/applettest":                   "the harness of the golden tests (D51), which only tests import",
		"github.com/xo/hail/applets/internal/dnsclient/dnstest":  "the server of the tests of dig, drill and nslookup, which only tests import",
		"github.com/xo/hail/applets/internal/moreutils/moretest": "the shell of the tests of the applets of moreutils, which only tests import",
		"github.com/xo/hail/applets/internal/scenetest":          "the harness that runs applets and their references on files that stand for a system, which only tests import",
		"github.com/xo/hail/applets/internal/openfiles/tapes":    "the recorded systems of the tests of lsof and lsfd, which only tests import",
		"github.com/xo/hail/applets/internal/sockets/sockettest": "the harness that compares ss and netstat with their references, which only tests import",
		"github.com/xo/hail/applets/internal/sysdev/sysdevtest":  "the harness of the trees of lspci, lsusb and lsscsi, which only tests import",
		"github.com/xo/hail/applets/internal/tinfo/tinfotest":    "the harness that compares tput and infocmp with their references, which only tests import",
		"github.com/xo/hail/applets/internal/wrap/wraptest":      "the harness of the tests of the wrappers, which only tests import",
	},
	exceptions: []exception{
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"main.go"},
			rules: []string{"exit", "stdio", "env", "dir", "process", "system", "import"},
			reason: "applet.Main and applet.Process run an applet as a whole process (D54). " +
				"They build the invocation from the arguments, the descriptors, the directory and the environment of the process, " +
				"and end the process with the status of the applet. Version reads the information of the build with runtime/debug. " +
				"sigdie ends the process by a signal",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"process_unix.go", "process_other.go"},
			rules: []string{"umask", "import"},
			reason: "applet.Process reads the umask once, at the start of a whole process, which AGENTS.md rule 4 allows. " +
				"sigdie tells whether SIGPIPE was ignored at the start",
		},
		{
			pkg:   "github.com/xo/hail/applets/all",
			files: []string{"perl.go", "python.go", "python3.go", "tmux.go"},
			rules: []string{"import"},
			reason: "These files put Python, Perl and tmux in the build (D76, D96). Each one always runs in a process of its own, " +
				"as a copy of hail (D52), so the rules for code that runs inside the shell do not hold for it",
		},
		{
			pkg:    "github.com/xo/hail/cmd/perl",
			files:  []string{"main.go"},
			rules:  []string{"import"},
			reason: "The standalone binary of a guest imports the guest, and runs nothing else (D95)",
		},
		{
			pkg:    "github.com/xo/hail/cmd/python",
			files:  []string{"main.go"},
			rules:  []string{"import"},
			reason: "The standalone binary of a guest imports the guest, and runs nothing else (D95)",
		},
		{
			pkg:    "github.com/xo/hail/cmd/python3",
			files:  []string{"main.go"},
			rules:  []string{"import"},
			reason: "The standalone binary of a guest imports the guest, and runs nothing else (D95)",
		},
		{
			pkg:    "github.com/xo/hail/cmd/tmux",
			files:  []string{"main.go"},
			rules:  []string{"import"},
			reason: "The standalone binary of a guest imports the guest, and runs nothing else (D95)",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"addknown.go"},
			rules: []string{"state"},
			reason: "AddKnown adds a command of a build that imports the package app, such as a guest (D52, W86). " +
				"app.Main calls it at start-up, before any shell or applet runs",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"task.go"},
			rules:  []string{"go"},
			reason: "applet.Go is the one place that starts a goroutine for an applet (D49)",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"flags.go"},
			rules: []string{"process"},
			reason: "inv.Parse runs ox with ox.Args and ox.Pipe from the invocation, and ox.NewContext only builds the help. " +
				"Neither reads the arguments or the files of the process",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"runner.go", "usage.go", "childkill_windows.go", "acts_windows.go"},
			rules: []string{"exec", "files", "import"},
			reason: "the runner of the wrappers (D57) starts a program through proc, the one package that starts a child (AGENTS.md rule 14). " +
				"It makes the pipes that join the child to the files of the invocation. " +
				"sameWriter compares two writers with reflect",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"host.go", "zone.go", "zone_tzdata.go"},
			rules: []string{"clock", "import"},
			reason: "the clock and the zones of the system are the parts of Host that inv.Now, inv.Sleep and inv.LoadZone use (D49). " +
				"time/tzdata gives the database of zones where the system has none",
		},
		{
			pkg: "github.com/xo/hail/applet",
			files: []string{
				"acts_unix.go", "affinity_linux.go", "childkill_unix.go",
				"descriptor_unix.go", "fileprobe_linux.go", "ids_unix.go", "ipc_darwin.go", "ipc_linux.go", "ipc_openbsd.go", "ipc_trap.go",
				"kernlog_linux.go", "namespaces_linux.go", "netconfig_bsd.go", "netconfig_darwin.go",
				"netconfig_dragonfly.go", "netconfig_freebsd.go",
				"netconfig_linux.go", "netconfig_media_darwin.go",
				"netconfig_netbsd.go", "netconfig_openbsd.go", "network.go",
				"acts_windows.go", "procs_cptime.go", "procs_darwin.go", "procs_freebsd.go",
				"procs_netbsd.go", "procs_openbsd.go", "procs_sysctl.go", "procs_windows.go",
				"privs_linux.go", "rangelock_linux.go", "rangelock_other.go", "sched_linux.go",
				"term_bsd.go", "term_linux.go", "term_other.go",
				"term_windows.go", "timesync_linux.go", "uname_openbsd.go", "uname_unix.go",
			},
			rules: []string{"system", "process", "import"},
			reason: "these files are the system parts of Host and of the invocation (D49), which a test replaces. " +
				"They make the system calls, read the IDs of the process, and reach the terminal through internal/tty",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"namespacefiles_linux.go"},
			rules: []string{"system", "files"},
			reason: "the part NamespaceFiles of Host opens the namespaces that have no path, for nsenter (D49, W303). " +
				"os.NewFile gives such a descriptor to proc, and no path goes around vfs",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"session_unix.go", "session_windows.go"},
			rules: []string{"signal", "system", "process", "import", "state"},
			reason: "the session of the terminal is the part of Host that waits for the keys and the changes of a terminal (W128). " +
				"It catches SIGWINCH, SIGCONT and, in a whole process, SIGTSTP, SIGINT, SIGQUIT, SIGTERM and SIGHUP while it is open, " +
				"and stops its own process at a stop with sigdie and kill, as less does. " +
				"It takes syscall.ForkLock while it opens the pipe that wakes it, as os/exec needs. " +
				"An applet in the shell gets SIGINT, SIGTERM and SIGHUP from the shell through its context, and stops at the gate of its job",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"background.go", "guard_linux.go", "guard_bsd.go"},
			rules: []string{"signal", "privilege", "import"},
			reason: "an applet that goes on as a process of its own, such as ssh-agent, catches the signals that end it, " +
				"so that it can remove its socket, and keeps its memory from a debugger and a core file. " +
				"Both do nothing for an applet in the shell",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"unfinished.go"},
			rules: []string{"signal", "import"},
			reason: "OpenUnfinished catches the signals that end an applet that is a process of its own, " +
				"so that they remove the files that the applet did not finish (W318). It does nothing for an applet in the shell",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"session_windows.go"},
			rules:  []string{"unsafe"},
			reason: "ReadConsoleInputW takes pointers, and golang.org/x/sys/windows has no wrapper for it",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"procs_darwin.go", "procs_windows.go"},
			rules: []string{"unsafe", "linkname"},
			reason: "the calls that read the processes of macOS and Windows take pointers, and golang.org/x/sys has no wrapper for them. " +
				"procs_darwin.go links to syscall.syscall6, as golang.org/x/sys/unix does",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"sockets_net.go", "sockets_tinygo_linux.go", "refused_windows.go", "refused_other.go"},
			rules: []string{"network", "system", "import"},
			reason: "the sockets of the system are the part of Host that looks up names and opens connections, listeners and sockets of datagrams " +
				"for nc and wget (D49, W157). A build by TinyGo on Linux makes the system calls of the sockets itself, " +
				"because its package net has no sockets of Unix, no local address and no CloseWrite",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"limits_unix.go", "socketlimit_unix.go"},
			rules:  []string{"system", "import"},
			reason: "the limits of the process are the part Limits of Host, for getconf (W327), and the limit of open files is an optional part of its Sockets, for an applet that opens many sockets at once (D49, W265)",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"proclimits_unix.go", "proclimits_linux.go", "proclimits_bsd.go", "oomscore_linux.go"},
			rules:  []string{"system", "privilege", "process", "files", "import"},
			reason: "the limits of a process and its adjustment for the end of memory are the parts ProcLimits and OOMScores of Host, for prlimit and choom (W332). prlimit(2) changes the limits of the process that the user names",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"exits_linux.go", "exits_bsd.go", "exits_windows.go"},
			rules: []string{"system", "clock", "import"},
			reason: "the end of a process that is no child is the part Exits of Host, for waitpid and pidwait (W332). " +
				"A call of the system waits for it with a time limit",
		},
		{
			pkg: "github.com/xo/hail/applet",
			files: []string{
				"icmp_unix.go", "icmp_linux.go", "icmp_mtu.go", "icmp_path_linux.go", "icmp_bsd.go", "icmp_darwin.go", "icmp_windows.go",
			},
			rules: []string{"network", "system", "clock", "state", "import"},
			reason: "the sockets of ICMP are the part of Host that sends the requests of ping and mtr (D49, W256), which a test replaces with its clock. " +
				"The part measures the time from a request to its answer, and waits for an answer in poll. " +
				"It takes syscall.ForkLock while it opens a socket, as os/exec needs",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"icmp_windows.go"},
			rules:  []string{"unsafe"},
			reason: "the functions of iphlpapi that send an echo request take pointers, and golang.org/x/sys/windows has no wrapper for them",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"socktable_windows.go"},
			rules:  []string{"system", "unsafe"},
			reason: "the functions of iphlpapi that list the sockets take pointers, and golang.org/x/sys/windows has no wrapper for them (D49, W262)",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"multicast_net.go"},
			rules:  []string{"network"},
			reason: "the groups of multicast of the links are an optional part of the SocketTable of Host, for netstat -g (D49, W262)",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"names_net.go", "names_tinygo_linux.go"},
			rules:  []string{"network", "clock"},
			reason: "the names of addresses are an optional part of the Resolver of Host (D49, W256)",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"fetch_js.go"},
			rules: []string{"import"},
			reason: "the function fetch of the browser is the part of Host that sends the requests of curl and wget in the browser build (D80), " +
				"and a program reaches it only through syscall/js",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"tls_go.go", "tls_roots.go"},
			rules: []string{"import"},
			reason: "inv.TLSClient starts TLS on a connection that the sockets of Host opened, and checks the chain of the server with crypto/x509, " +
				"so that wget writes each fault of the certificate as GNU Wget does (W157). The authorities of a system with none are the list of Mozilla, " +
				"in a package of golang.org/x/crypto (D83)",
		},
		{
			pkg:    "github.com/xo/hail/applet",
			files:  []string{"debug_on.go"},
			rules:  []string{"system"},
			reason: "a build with the tag appletdebug prints the stack of a panic in an applet with runtime/debug (D56)",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"mounter_bsd.go", "mounter_freebsd.go", "mounter_linux.go", "mounter_other.go", "mountflags_darwin.go", "mountflags_dragonfly.go", "mountflags_freebsd.go", "mountflags_netbsd.go", "mountflags_openbsd.go"},
			rules: []string{"system", "process", "import", "unsafe", "clock"},
			reason: "these files are the part Mounter of Host (W289), which a test replaces. They make the calls that mount and unmount. " +
				"The calls fsconfig and nmount take pointers that golang.org/x/sys/unix has no wrapper for",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"loops_linux.go"},
			rules: []string{"system", "process", "import", "clock"},
			reason: "this file is the part Loops of Host (W302), which a test replaces. It makes the calls that set up a loop device for losetup and mount, " +
				"and a device that another process took needs a short wait",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"acts_unix.go", "sched_linux.go", "privs_linux.go"},
			rules: []string{"privilege"},
			reason: "the system parts of renice, chrt, taskset and setpriv change the priority or the policy of the process that the user names, " +
				"as the GNU program does, or read the settings of the process with prctl",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"ipc_linux.go", "netconfig_media_darwin.go", "privs_linux.go", "sched_linux.go"},
			rules: []string{"unsafe"},
			reason: "the system calls of System V IPC, prctl, sched_setattr and the ioctl SIOCGIFMEDIA of macOS take pointers, " +
				"and golang.org/x/sys/unix has no wrapper that the parts need",
		},
		{
			pkg: "github.com/xo/hail/applet",
			files: []string{
				"blocks_bsd.go", "blocks_darwin.go", "blocks_dragonfly.go", "blocks_freebsd.go",
				"blocks_netbsd.go", "blocks_openbsd.go", "blocks_windows.go",
				"hostid_bsd.go", "hostid_windows.go",
				"kernlog_bsd.go", "kernlog_darwin.go", "kernlog_openbsd.go", "kernlog_sysctl.go",
				"mounts_bsd.go", "mounts_netbsd.go", "mounts_openbsd.go", "mounts_statfs.go", "mounts_windows.go",
				"params_call.go", "params_netbsd.go", "params_oid.go", "params_openbsd.go",
				"params_trap_bsd.go", "params_trap_darwin.go", "processor_bsd.go", "uname_windows.go",
			},
			rules: []string{"system", "process", "import"},
			reason: "these files are the system parts of Host of macOS, the BSD systems and Windows (D49), which a test replaces: " +
				"the parameters and the messages of the kernel, the mounts, the block devices and the names of the system",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"btopstat_freebsd.go", "btopstat_sysctl.go", "btopstat_windows.go"},
			rules: []string{"system", "process", "import"},
			reason: "the part Counters of Host (D49, D91) reads the disks, the interfaces, the processors and the battery " +
				"for btop, and a test replaces it",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"btopstat_windows.go"},
			rules: []string{"network"},
			reason: "the part Counters of Host gives the addresses of the interfaces of Windows with their counters (D91). " +
				"It opens no connection",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"btopstat_darwin.go", "btopstat_windows.go"},
			rules: []string{"unsafe"},
			reason: "host_processor_info of macOS, and GetIfTable2Ex and GetSystemPowerStatus of Windows, give memory of C (D91). " +
				"btopstat_darwin.go calls libSystem in the way of procs_darwin.go",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"blocks_darwin.go", "blocks_netbsd.go", "kernlog_darwin.go", "params_call.go", "params_netbsd.go"},
			rules: []string{"unsafe"},
			reason: "the system calls sysctl(3) by number, proc_info and the ioctls of the disks take pointers, " +
				"and golang.org/x/sys/unix has no wrapper for them",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"watch_unix.go", "watch_linux.go", "watch_kqueue.go", "watch_windows.go"},
			rules: []string{"system", "import", "files", "state"},
			reason: "these files are the part Watcher of Host (W337), which a test replaces: " +
				"inotify, kqueue and ReadDirectoryChangesW for entr and inotifywait. " +
				"They take syscall.ForkLock while they open a kqueue and the pipe that ends a wait, as os/exec needs",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"watch_windows.go"},
			rules: []string{"unsafe"},
			reason: "ReadDirectoryChangesW writes its records to a buffer that is aligned to four bytes, " +
				"and golang.org/x/sys/windows takes a pointer to its first byte",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"cpus_bsd.go", "cpus_darwin.go", "cpus_windows.go", "diskio_windows.go"},
			rules: []string{"system", "import"},
			reason: "these files are the parts CPUs and DiskIO of Host (W263), which a test replaces: " +
				"the description of the processors for lscpu, and the counters of the disks for iostat",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"cpus_windows.go"},
			rules: []string{"unsafe"},
			reason: "GetLogicalProcessorInformationEx takes a pointer, " +
				"and golang.org/x/sys/windows has no wrapper for it",
		},
		{
			pkg: "github.com/xo/hail/applet",
			files: []string{
				"ioctl_bsd.go", "iokit_darwin.go", "pci_freebsd.go", "pci_netbsd.go", "pci_openbsd.go", "pci_windows.go",
				"scsi_windows.go", "setupapi_windows.go", "usb_freebsd.go", "usb_netbsd.go", "usb_openbsd.go", "usb_windows.go",
			},
			rules: []string{"system", "import"},
			reason: "these files are the parts PCI, USB and SCSI of Host (W288), which a test replaces: " +
				"the devices for lspci, lsusb and lsscsi",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"ioctl_bsd.go", "iokit_darwin.go", "pci_freebsd.go", "usb_freebsd.go", "usb_netbsd.go", "usb_openbsd.go"},
			rules: []string{"unsafe"},
			reason: "the ioctls of /dev/pci and of the nodes of USB take structures that hold pointers, " +
				"and IOKit of macOS gives pointers. golang.org/x/sys/unix has no wrapper for them",
		},
		{
			pkg:   "github.com/xo/hail/applet",
			files: []string{"term_linux.go"},
			rules: []string{"files"},
			reason: "the terminal part reads the link of a descriptor in /proc/self/fd, as ttyname of glibc does. " +
				"vfs has no view of the descriptors of the process",
		},
		{
			pkg:   "github.com/xo/hail/applets/sort",
			files: []string{"parallel.go"},
			rules: []string{"go"},
			reason: "inParallel recovers a panic in each goroutine, waits for every goroutine, and raises the panic again on the goroutine of the applet, " +
				"as applet.Go and Task.Wait do",
		},
		{
			pkg:   "github.com/xo/hail/applets/bc",
			files: []string{"grammar.go"},
			rules: []string{"stdio"},
			reason: "goyacc writes this file. Its parser prints its steps only when yyDebug is not 0, " +
				"and no code sets yyDebug (D77)",
		},
		{
			pkg:   "github.com/xo/hail/applets/awk/internal/goawk/interp",
			files: []string{"native.go"},
			rules: []string{"import"},
			reason: "the copy of GoAWK (D60) calls the Go functions of Config.Funcs with reflect. " +
				"The applet awk gives it the functions of GNU awk that way",
		},
		{
			pkg:   "github.com/xo/hail/applets/awk/internal/goawk/interp",
			files: []string{"iostream.go"},
			rules: []string{"files", "import"},
			reason: "the copy of GoAWK (D60) joins a command to the program with os.Pipe, as applet.ProcessRunner does, and opens no file. " +
				"sameWriter compares two writers with reflect",
		},
		{
			pkg:   "github.com/xo/hail/applets/awk/internal/goawk/internal/resolver",
			files: []string{"resolve.go"},
			rules: []string{"import"},
			reason: "the copy of GoAWK (D60) reads the types of the Go functions of Config.Funcs with reflect. " +
				"The applet awk gives no Funcs",
		},
		{
			pkg:   "github.com/xo/hail/applets/awk/internal/goawk/interp",
			files: []string{"interp.go"},
			rules: []string{"state"},
			reason: "the copy of GoAWK (D60) gives each run a *rand.Rand of its own for rand() and srand(). " +
				"It calls no function of math/rand that uses the state of the package",
		},
		{
			pkg:   "github.com/xo/hail/applets/awk/internal/goawk/interp",
			files: []string{"iostream.go"},
			rules: []string{"go"},
			reason: "the copy of GoAWK (D60) runs the command of cmd | getline and print | cmd in a goroutine, joined to the program by a pipe. " +
				"close() and the end of the program wait for it, and a panic in it is raised again on the goroutine of the applet, as applet.Go does",
		},
		{
			pkg:   "github.com/xo/hail/applets/git",
			files: []string{"fs.go"},
			rules: []string{"import"},
			reason: "the file system of go-git joins names as the system does, so the method Join calls filepath.Join. " +
				"It only computes, and the other methods turn each name into the form of vfs (D124)",
		},
		{
			pkg:   "github.com/xo/hail/applets/timeout",
			files: []string{"timeout.go"},
			rules: []string{"clock"},
			reason: "the timer of timeout runs beside the child, in a select, and the Clock of Host has no timer. " +
				"GNU timeout uses the clock of the system too",
		},
	},
}
