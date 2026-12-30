package ipc

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of ipcs and ipcrm and compares the answers with
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ipcs)
	applettest.Golden(t, Ipcrm)
}

// files are the files of a host in memory with objects of each kind.
var files = map[string]string{
	"etc/passwd": "root:x:0:0::/root:/bin/sh\nken:x:1000:1000::/home/ken:/bin/sh\n",
	"etc/group":  "root:x:0:\nusers:x:100:\n",
	"proc/sysvipc/msg": "       key      msqid perms      cbytes       qnum lspid lrpid   uid   gid  cuid  cgid      stime      rtime      ctime\n" +
		" 305441741          0   640        1511          2 898137     0  1000   100  1000  1000 1796564222          0 1796564222\n",
	"proc/sysvipc/sem": "       key      semid perms      nsems   uid   gid  cuid  cgid      otime      ctime\n" +
		"-381937703          3   666          1  1000  1000  1000  1000          0 1796432856\n" +
		"     39612         16   660          3  2000  1000     0     0 1796564737 1796564737\n",
	"proc/sysvipc/shm": "       key      shmid perms                  size  cpid  lpid nattch   uid   gid  cuid  cgid      atime      dtime      ctime                   rss                  swap\n" +
		"     22136         51   600                 12293 898137     0      0  1000  1000  1000  1000          0          0 1796564222                     0                     0\n" +
		"         0         52  1644               1572864 931838 931838      1  1000  1000  1000  1000 1796564737          0 1796564737                  8192                  4096\n",
	"proc/sys/kernel/msgmni": "32000\n",
	"proc/sys/kernel/msgmax": "8192\n",
	"proc/sys/kernel/msgmnb": "16384\n",
	"proc/sys/kernel/shmmni": "4096\n",
	"proc/sys/kernel/shmmax": "18446744073692774399\n",
	"proc/sys/kernel/shmall": "18446744073692774399\n",
	"proc/sys/kernel/sem":    "32000\t1024000000\t500\t32000\n",
}

// memHost returns a host whose /proc and /etc are the files files.
func memHost(t *testing.T, files map[string]string) (*vfs.Mem, applet.Host) {
	t.Helper()
	mem := vfs.NewMem()
	names := slices.Sorted(maps.Keys(files))
	for _, name := range names {
		dir := path.Dir(name)
		for i := range dir {
			if dir[i] == '/' {
				_ = mem.Mkdir(dir[:i], 0o755)
			}
		}
		_ = mem.Mkdir(dir, 0o755)
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(files[name]))
		f.Close()
	}
	return mem, applet.Host{Procs: &applet.FileProcs{FS: mem}, Users: &applet.FileUsers{FS: mem}, IPC: &fakeIPC{}}
}

// fakeIPC is a part IPC that removes the IDs in ids, and gives each
// semaphore the value of its number.
type fakeIPC struct {
	ids     []int
	removed []string
	noStat  bool
}

func (f *fakeIPC) Remove(kind applet.IPCKind, id int) error {
	if !slices.Contains(f.ids, id) {
		return syscall.EINVAL
	}
	if id == 13 {
		return syscall.EPERM
	}
	f.removed = append(f.removed, fmt.Sprint(kind, ":", id))
	return nil
}

func (f *fakeIPC) Semaphore(_, num int) (applet.Semaphore, error) {
	return applet.Semaphore{Value: num, PID: 100 + num}, nil
}

// QueueBytes gives the queue 0 a limit of 2048 bytes, and fails for
// every other queue.
func (f *fakeIPC) QueueBytes(id int) (uint64, error) {
	if id == 0 && !f.noStat {
		return 2048, nil
	}
	return 0, syscall.EACCES
}

func (f *fakeIPC) UnlinkQueue(name string) error {
	if name == "/q" {
		f.removed = append(f.removed, name)
		return nil
	}
	return syscall.ENOENT
}

// run runs the applet cmd on the host host.
func run(cmd *applet.Command, mem *vfs.Mem, host applet.Host, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C", "TZ=UTC"}, applettest.NumericEnv(mem)...), Host: host, Applet: cmd.Name,
	}
	var st int
	if cmd == Ipcs {
		st = ipcs(context.Background(), inv, 4096).Status
	} else {
		st = cmd.Run(context.Background(), inv).Status
	}
	return stdout.String(), stderr.String(), st
}

// TestIpcs lists the objects of a /proc in memory. Each form matched what
// ipcs of util-linux 2.42.4 printed for the same objects on Linux.
func TestIpcs(t *testing.T) {
	mem, host := memHost(t, files)
	tests := []struct {
		args           []string
		stdout, stderr string
		status         int
	}{
		{[]string{}, "\n------ Message Queues --------\nkey        msqid      owner      perms      used-bytes   messages    \n0x1234abcd 0          ken        640        1511         2           \n\n------ Shared Memory Segments --------\nkey        shmid      owner      perms      bytes      nattch     status      \n0x00005678 51         ken        600        12293      0                       \n0x00000000 52         ken        644        1572864    1          dest         \n\n------ Semaphore Arrays --------\nkey        semid      owner      perms      nsems     \n0xe93c17d9 3          ken        666        1         \n0x00009abc 16         2000       660        3         \n\n", "", 0},
		{[]string{"-t"}, "\n------ Message Queues Send/Recv/Change Times --------\nmsqid    owner      send                 recv                 change              \n0        ken        Dec  6 13:37:02      Not set              Dec  6 13:37:02     \n\n------ Shared Memory Attach/Detach/Change Times --------\nshmid      owner      attached             detached             changed             \n51         ken        Not set              Not set              Dec  6 13:37:02     \n52         ken        Dec  6 13:45:37      Not set              Dec  6 13:45:37     \n\n------ Semaphore Operation/Change Times --------\nsemid    owner      last-op                    last-changed              \n3        ken         Not set                    Sat Dec  5 01:07:36 2026  \n16       2000        Sun Dec  6 13:45:37 2026   Sun Dec  6 13:45:37 2026  \n\n", "", 0},
		{[]string{"-p"}, "\n------ Message Queues PIDs --------\nmsqid      owner      lspid      lrpid     \n0        ken         898137         0\n\n------ Shared Memory Creator/Last-op PIDs --------\nshmid      owner      cpid       lpid      \n51         ken        898137     0         \n52         ken        931838     931838    \n\n\n", "", 0},
		{[]string{"-c"}, "\n------ Message Queues Creators/Owners --------\nmsqid      perms      cuid       cgid       uid        gid       \n0          640        ken        1000       ken        users     \n\n------ Shared Memory Segment Creators/Owners --------\nshmid      perms      cuid       cgid       uid        gid       \n51         600        ken        1000       ken        1000      \n52         644        ken        1000       ken        1000      \n\n------ Semaphore Arrays Creators/Owners --------\nsemid      perms      cuid       cgid       uid        gid       \n3          666        ken        1000       ken        1000      \n16         660        root       root       2000       1000      \n\n", "", 0},
		{[]string{"-l"}, "\n------ Messages Limits --------\nmax queues system wide = 32000\nmax size of message (bytes) = 8192\ndefault max size of queue (bytes) = 16384\n\n------ Shared Memory Limits --------\nmax number of segments = 4096\nmax seg size (kbytes) = 18014398509465599\nmax total shared memory (kbytes) = 18446744073709551612\nmin seg size (bytes) = 1\n\n------ Semaphore Limits --------\nmax number of arrays = 32000\nmax semaphores per array = 32000\nmax semaphores system wide = 1024000000\nmax ops per semop call = 500\nsemaphore max value = 32767\n\n", "", 0},
		{[]string{"-u"}, "\n------ Messages Status --------\nallocated queues = 1\nused headers = 2\nused space = 1511 bytes\n\n------ Shared Memory Status --------\nsegments allocated 2\npages allocated 388\npages resident  2\npages swapped   1\nSwap performance: 0 attempts\t 0 successes\n\n------ Semaphore Status --------\nused arrays = 2\nallocated semaphores = 4\n\n", "", 0},
		{[]string{"--human"}, "\n------ Message Queues --------\nkey        msqid      owner      perms      size         messages    \n0x1234abcd 0          ken        640          1.5K       2           \n\n------ Shared Memory Segments --------\nkey        shmid      owner      perms      size       nattch     status      \n0x00005678 51         ken        600           12K     0                       \n0x00000000 52         ken        644          1.5M     1          dest         \n\n------ Semaphore Arrays --------\nkey        semid      owner      perms      nsems     \n0xe93c17d9 3          ken        666        1         \n0x00009abc 16         2000       660        3         \n\n", "", 0},
		{[]string{"-l", "-b"}, "\n------ Messages Limits --------\nmax queues system wide = 32000\nmax size of message (bytes) = 8192\ndefault max size of queue (bytes) = 16384\n\n------ Shared Memory Limits --------\nmax number of segments = 4096\nmax seg size (bytes) = 18446744073692774399\nmax total shared memory (bytes) = 18446744073709547520\nmin seg size (bytes) = 1\n\n------ Semaphore Limits --------\nmax number of arrays = 32000\nmax semaphores per array = 32000\nmax semaphores system wide = 1024000000\nmax ops per semop call = 500\nsemaphore max value = 32767\n\n", "", 0},
		{[]string{"-l", "--human"}, "\n------ Messages Limits --------\nmax queues system wide = 32000\nmax size of message = 8K\ndefault max size of queue = 16K\n\n------ Shared Memory Limits --------\nmax number of segments = 4096\nmax seg size = 16E\nmax total shared memory = 16E\nmin seg size = 1B\n\n------ Semaphore Limits --------\nmax number of arrays = 32000\nmax semaphores per array = 32000\nmax semaphores system wide = 1024000000\nmax ops per semop call = 500\nsemaphore max value = 32767\n\n", "", 0},
		{[]string{"-u", "-b"}, "\n------ Messages Status --------\nallocated queues = 1\nused headers = 2\nused space (bytes) = 1511\n\n------ Shared Memory Status --------\nsegments allocated 2\npages allocated 388\npages resident  2\npages swapped   1\nSwap performance: 0 attempts\t 0 successes\n\n------ Semaphore Status --------\nused arrays = 2\nallocated semaphores = 4\n\n", "", 0},
		{[]string{"-u", "--human"}, "\n------ Messages Status --------\nallocated queues = 1\nused headers = 2\nused space = 1.5K\n\n------ Shared Memory Status --------\nsegments allocated 2\npages allocated 388\npages resident  2\npages swapped   1\nSwap performance: 0 attempts\t 0 successes\n\n------ Semaphore Status --------\nused arrays = 2\nallocated semaphores = 4\n\n", "", 0},
		{[]string{"-q", "-i", "0"}, "\nMessage Queue msqid=0\nuid=1000\tgid=100\tcuid=1000\tcgid=1000\tmode=0640\ncbytes=1511\tqbytes=2048\tqnum=2\tlspid=898137\tlrpid=0\nsend_time=Sun Dec  6 13:37:02 2026  \nrcv_time=Not set                   \nchange_time=Sun Dec  6 13:37:02 2026  \n\n", "", 0},
		{[]string{"-q", "-i", "0", "--human"}, "\nMessage Queue msqid=0\nuid=1000\tgid=100\tcuid=1000\tcgid=1000\tmode=0640\ncsize=1.5K\tqsize=2K\tqnum=2\tlspid=898137\tlrpid=0\nsend_time=Sun Dec  6 13:37:02 2026  \nrcv_time=Not set                   \nchange_time=Sun Dec  6 13:37:02 2026  \n\n", "", 0},
		{[]string{"-m", "-i", "52"}, "\nShared memory Segment shmid=52\nuid=1000\tgid=1000\tcuid=1000\tcgid=1000\nmode=01644\taccess_perms=0644\nbytes=1572864\tlpid=931838\tcpid=931838\tnattch=1\natt_time=Sun Dec  6 13:45:37 2026  \ndet_time=Not set                   \nchange_time=Sun Dec  6 13:45:37 2026  \n\n", "", 0},
		{[]string{"-m", "-i", "51", "--human"}, "\nShared memory Segment shmid=51\nuid=1000\tgid=1000\tcuid=1000\tcgid=1000\nmode=0600\taccess_perms=0600\nsize=12K\tlpid=0\tcpid=898137\tnattch=0\natt_time=Not set                   \ndet_time=Not set                   \nchange_time=Sun Dec  6 13:37:02 2026  \n\n", "", 0},
		{[]string{"-s", "-i", "16"}, "\nSemaphore Array semid=16\nuid=2000\t gid=1000\t cuid=0\t cgid=0\nmode=0660, access_perms=0660\nnsems = 3\notime = Sun Dec  6 13:45:37 2026  \nctime = Sun Dec  6 13:45:37 2026  \nsemnum     value      ncount     zcount     pid       \n0          0          0          0          100       \n1          1          0          0          101       \n2          2          0          0          102       \n\n", "", 0},
		{[]string{"-s", "-i", "99"}, "", "ipcs: id 99 not found\n", 0},
		{[]string{"-t", "-p", "-m"}, "\n------ Shared Memory Creator/Last-op PIDs --------\nshmid      owner      cpid       lpid      \n51         ken        898137     0         \n52         ken        931838     931838    \n\n", "", 0},
	}
	for _, test := range tests {
		stdout, stderr, st := run(Ipcs, mem, host, test.args...)
		if stdout != test.stdout || stderr != test.stderr || st != test.status {
			t.Errorf("%v:\ngot  %q, %q, %d\nwant %q, %q, %d", test.args, stdout, stderr, st, test.stdout, test.stderr, test.status)
		}
	}
}

// TestQueueBytesDenied shows a queue whose IPC_STAT fails. ipcs of
// util-linux 2.42.4 showed qbytes=0 for a queue of mode 0200.
func TestQueueBytesDenied(t *testing.T) {
	mem, host := memHost(t, files)
	host.IPC = &fakeIPC{noStat: true}
	stdout, _, st := run(Ipcs, mem, host, "-q", "-i", "0")
	if want := "cbytes=1511\tqbytes=0\tqnum=2"; !strings.Contains(stdout, want) || st != 0 {
		t.Errorf("got %q, %d, want %q", stdout, st, want)
	}
}

// TestIpcrm removes objects of a fake host.
func TestIpcrm(t *testing.T) {
	files := maps.Clone(files)
	files["dev/shm/seg"] = ""
	files["dev/shm/sem.lock"] = ""
	files["dev/mqueue/q"] = ""
	tests := []struct {
		args           []string
		stdout, stderr string
		status         int
		removed        []string
	}{
		{[]string{"-v", "-Q", "0x1234abcd", "-m", "52"}, "removing message queue id `0'\nremoving shared memory segment id `52'\n", "", 0, []string{"0:0", "2:52"}},
		{[]string{"-S", "39612", "-s", "3"}, "", "ipcrm: invalid id (3)\n", 1, []string{"1:16"}},
		{[]string{"-M", "0x5678"}, "", "ipcrm: permission denied for key (0x5678)\n", 1, nil},
		{[]string{"shm", "51", "x", "52"}, "", "ipcrm: invalid id: x\n", 1, []string{"2:51", "2:52"}},
		{[]string{"-v", "--posix-shmem", "/seg", "--posix-semaphore", "lock", "--posix-mqueue", "/q"},
			"removing POSIX shared memory `/seg'\nremoving POSIX semaphore `lock'\nremoving POSIX message queue `/q'\n", "", 0, []string{"/q"}},
		{[]string{"--posix-shmem", "seg/x"}, "", "ipcrm: name failed: Invalid argument\n", 1, nil},
		{[]string{"-a"}, "", "", 0, []string{"2:51", "2:52", "0:0", "1:3", "1:16", "/q"}},
		{[]string{"--all=msg"}, "", "", 0, []string{"0:0"}},
		{[]string{"--all=x"}, "", "ipcrm: unknown argument: x\nTry 'ipcrm --help' for more information.\n", 1, nil},
	}
	for _, test := range tests {
		mem, host := memHost(t, files)
		fake := &fakeIPC{ids: []int{0, 3, 16, 51, 52}}
		if test.args[0] == "-M" {
			fake.ids = []int{13}
			mem.Remove("proc/sysvipc/shm")
			f, _ := vfs.OpenFile(mem, "proc/sysvipc/shm", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
			f.Write([]byte("key shmid\n22136 13\n"))
			f.Close()
		}
		if test.args[0] == "-S" {
			fake.ids = []int{16}
		}
		host.IPC = fake
		stdout, stderr, st := run(Ipcrm, mem, host, test.args...)
		if stdout != test.stdout || stderr != test.stderr || st != test.status || !slices.Equal(fake.removed, test.removed) {
			t.Errorf("%v:\ngot  %q, %q, %d, %v\nwant %q, %q, %d, %v", test.args, stdout, stderr, st, fake.removed, test.stdout, test.stderr, test.status, test.removed)
		}
	}
}

// TestNumeric checks the sizes in a locale with a comma as the decimal sign.
func TestNumeric(t *testing.T) {
	mem, host := memHost(t, files)
	applettest.CommaLocale(t, mem)
	stdout, stderr, st := run(Ipcs, mem, host, "--human")
	if !strings.Contains(stdout, " 1,5K ") || !strings.Contains(stdout, " 1,5M ") || strings.Contains(stdout, "1.5") || stderr != "" || st != 0 {
		t.Errorf("got status %d, %q, %q", st, stdout, stderr)
	}
	for args, want := range map[string]string{"-m": "1,5M", "-q": "1,5K", "": "0,05%", "-m -J": "1.5M", "-J": "0.05%"} {
		stdout, stderr, st := run(Lsipc, mem, host, strings.Fields(args)...)
		if !strings.Contains(stdout, want) || strings.Contains(stdout, strings.NewReplacer(",", ".", ".", ",").Replace(want)) || stderr != "" || st != 0 {
			t.Errorf("lsipc %s = %d, %q, %q, want %s in it", args, st, stdout, stderr, want)
		}
	}
	ipc := &makerIPC{}
	host.IPC = ipc
	if stdout, stderr, st := run(Ipcmk, mem, host, "-M", "1,5K"); st != 0 || strings.Join(ipc.made, "|") != "0 1536 644" && strings.Join(ipc.made, "|") != "2 1536 644" {
		t.Errorf("ipcmk = %d, %q, %q, made %q", st, stdout, stderr, ipc.made)
	}
	if _, stderr, st := run(Ipcmk, mem, host, "-M", "1.5K"); st != 1 || stderr != "ipcmk: failed to parse size: '1.5K': Invalid argument\n" {
		t.Errorf("ipcmk of a point = %d, %q", st, stderr)
	}
}
