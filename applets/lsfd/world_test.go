//go:build linux && !tinygo

package lsfd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// roleVar tells the test program which part of the scene it plays, instead of
// the tests.
const roleVar = "HAIL_LSFD_ROLE"

// dirVar names the folder for the results of the scene.
const dirVar = "HAIL_LSFD_DIR"

// The scene is in a folder of its own, so that no name of the host is in it.
const (
	sceneRoot = "/mnt"
	sceneDir  = sceneRoot + "/w"
)

// init keeps the first goroutine on the first thread, whose name is the name
// of the process.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	var err error
	switch os.Getenv(roleVar) {
	case "":
		runtime.UnlockOSThread()
		os.Exit(m.Run())
	case "scene":
		err = playScene()
	case "main":
		err = playMain()
	case "child":
		err = playChild()
	case "applet":
		err = playApplet(os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	os.Exit(0)
}

// wait takes the name comm, says that the process is ready and what its child
// is, and waits for the end of its input.
func wait(comm string, child int) error {
	if err := os.WriteFile("/proc/self/comm", []byte(comm), 0); err != nil {
		return err
	}
	fmt.Println("ready", child)
	_, err := io.Copy(io.Discard, os.Stdin)
	return err
}

// opener opens the files of the scene, each at the next descriptor.
type opener struct {
	next int
	err  error
}

// put moves the descriptor fd to the next one.
func (o *opener) put(fd int, err error) int {
	if o.err != nil {
		return -1
	}
	if err == nil {
		err = unix.Dup3(fd, o.next, unix.O_CLOEXEC)
		_ = unix.Close(fd)
	}
	if err != nil {
		o.err = fmt.Errorf("opening descriptor %d of the scene: %w", o.next, err)
	}
	o.next++
	return o.next - 1
}

// do keeps the error of a step.
func (o *opener) do(what string, err error) {
	if o.err == nil && err != nil {
		o.err = fmt.Errorf("%s, at descriptor %d of the scene: %w", what, o.next, err)
	}
}

// file opens a file of the scene, with n bytes in it.
func (o *opener) file(name string, flags, n int) int {
	fd := o.put(unix.Open(name, flags, 0o644))
	if n > 0 && o.err == nil {
		_, o.err = unix.Write(fd, make([]byte, n))
	}
	return fd
}

// socket opens a socket, and binds it to local or connects it to peer.
func (o *opener) socket(domain, typ, proto int, local, peer unix.Sockaddr, listen bool) int {
	fd := o.put(unix.Socket(domain, typ, proto))
	if o.err == nil && local != nil {
		o.do("bind", unix.Bind(fd, local))
	}
	if o.err == nil && listen {
		o.do("listen", unix.Listen(fd, 5))
	}
	if o.err == nil && peer != nil {
		o.do("connect", unix.Connect(fd, peer))
	}
	return fd
}

// accept takes a connection of the listener fd.
func (o *opener) accept(fd int) int {
	if o.err != nil {
		return -1
	}
	c, _, err := unix.Accept(fd)
	return o.put(c, err)
}

// timer opens a timer of the clock clock, which ends after first.
func (o *opener) timer(clock int, first, interval time.Duration) {
	fd := o.put(unix.TimerfdCreate(clock, 0))
	if o.err == nil && first > 0 {
		o.do("timer", unix.TimerfdSettime(fd, 0, &unix.ItimerSpec{Value: unix.NsecToTimespec(int64(first)), Interval: unix.NsecToTimespec(int64(interval))}, nil))
	}
}

// mqueue opens the queue of messages name.
func mqueue(name string, flags int) (int, error) {
	p, err := unix.BytePtrFromString(name)
	if err != nil {
		return -1, err
	}
	fd, _, errno := unix.Syscall6(unix.SYS_MQ_OPEN, uintptr(unsafe.Pointer(p)), uintptr(flags), 0o644, 0, 0, 0)
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

// ioUring makes a ring.
func ioUring() (int, error) {
	var params [120]byte
	fd, _, errno := unix.Syscall(unix.SYS_IO_URING_SETUP, 4, uintptr(unsafe.Pointer(&params)), 0)
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

// tunIface makes the open file fd of /dev/net/tun the interface name.
func tunIface(fd int, name string) error {
	r, err := unix.NewIfreq(name)
	if err != nil {
		return err
	}
	r.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
	return unix.IoctlIfreq(fd, unix.TUNSETIFF, r)
}

// playMain is the process of the scene with a file of each kind.
func playMain() error {
	o := &opener{next: 10}
	const rw, create = unix.O_RDWR, unix.O_CREAT
	o.file("reg", rw|create, 11)
	o.file("reg", unix.O_RDONLY, 0)
	o.file("app", unix.O_WRONLY|unix.O_APPEND|unix.O_NONBLOCK|create, 100)
	o.file("gone", rw|create, 300)
	o.file("sub", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	o.file("sub/deep", unix.O_PATH, 0)
	o.file("fifo", rw, 0)
	var p [2]int
	err := unix.Pipe(p[:])
	r := o.put(p[0], err)
	w := o.put(p[1], err)
	o.file("/dev/null", rw, 0)
	o.file("/dev/zero", unix.O_RDONLY, 0)
	o.file("bad\tn\x01a\x1bme\xff é \\x", unix.O_WRONLY|create, 0)
	o.put(unix.MemfdCreate("mymem", 0))
	e := o.put(unix.Eventfd(0, 0))
	o.put(unix.Eventfd(0, unix.EFD_NONBLOCK))
	ep := o.put(unix.EpollCreate1(0))
	for _, fd := range []int{e, r} {
		if o.err == nil {
			o.do("epoll", unix.EpollCtl(ep, unix.EPOLL_CTL_ADD, fd, &unix.EpollEvent{Events: unix.EPOLLIN, Fd: int32(fd)}))
		}
	}
	o.put(unix.EpollCreate1(0))
	in := o.put(unix.InotifyInit1(0))
	for _, name := range []string{"sub", "reg", "other"} {
		if o.err == nil {
			_, err := unix.InotifyAddWatch(in, name, unix.IN_CREATE)
			o.do("inotify", err)
		}
	}
	o.put(unix.InotifyInit1(0))
	mask := &unix.Sigset_t{}
	// A word of the set has 32 or 64 bits.
	for _, sig := range []unix.Signal{unix.SIGINT, unix.SIGUSR1, 34, 64} {
		n, bits := int(sig)-1, int(unsafe.Sizeof(mask.Val[0]))*8
		mask.Val[n/bits] |= 1 << (n % bits)
	}
	o.put(unix.Signalfd(-1, mask, 0))
	o.put(unix.Signalfd(-1, &unix.Sigset_t{}, 0))
	o.timer(unix.CLOCK_MONOTONIC, 0, 0)
	o.timer(unix.CLOCK_REALTIME, 0, 0)
	o.timer(unix.CLOCK_BOOTTIME, time.Nanosecond, 0)
	o.put(unix.PidfdOpen(os.Getpid(), 0))
	if o.err == nil {
		o.put(ioUring())
	}

	sp, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	o.put(sp[0], err)
	pair := o.put(sp[1], err)
	l := o.socket(unix.AF_UNIX, unix.SOCK_STREAM, 0, &unix.SockaddrUnix{Name: sceneDir + "/usock"}, nil, true)
	o.socket(unix.AF_UNIX, unix.SOCK_STREAM, 0, nil, &unix.SockaddrUnix{Name: sceneDir + "/usock"}, false)
	half := o.accept(l)
	if o.err == nil {
		o.do("shutdown", unix.Shutdown(half, unix.SHUT_WR))
	}
	o.socket(unix.AF_UNIX, unix.SOCK_DGRAM, 0, &unix.SockaddrUnix{Name: "@abs"}, nil, false)
	o.socket(unix.AF_UNIX, unix.SOCK_SEQPACKET, 0, &unix.SockaddrUnix{Name: "@seq"}, nil, true)
	o.socket(unix.AF_UNIX, unix.SOCK_STREAM, 0, nil, nil, false)
	lo, lo6 := [4]byte{127, 0, 0, 1}, [16]byte{15: 1}
	ssh := &unix.SockaddrInet4{Addr: lo, Port: 22}
	l = o.socket(unix.AF_INET, unix.SOCK_STREAM, 0, ssh, nil, true)
	o.socket(unix.AF_INET, unix.SOCK_STREAM, 0, &unix.SockaddrInet4{Addr: lo, Port: 40001}, ssh, false)
	o.accept(l)
	l = o.socket(unix.AF_INET6, unix.SOCK_STREAM, 0, &unix.SockaddrInet6{Port: 8080}, nil, true)
	o.socket(unix.AF_INET, unix.SOCK_STREAM, 0, &unix.SockaddrInet4{Addr: lo, Port: 40002}, &unix.SockaddrInet4{Addr: lo, Port: 8080}, false)
	o.accept(l)
	o.socket(unix.AF_INET6, unix.SOCK_STREAM, 0, &unix.SockaddrInet6{Addr: lo6, Port: 40003}, &unix.SockaddrInet6{Addr: lo6, Port: 8080}, false)
	o.accept(l)
	o.socket(unix.AF_INET, unix.SOCK_STREAM, 0, nil, nil, false)
	o.socket(unix.AF_INET, unix.SOCK_DGRAM, 0, &unix.SockaddrInet4{Port: 53}, nil, false)
	o.socket(unix.AF_INET, unix.SOCK_DGRAM, 0, &unix.SockaddrInet4{Addr: lo, Port: 40004}, &unix.SockaddrInet4{Addr: lo, Port: 53}, false)
	o.socket(unix.AF_INET6, unix.SOCK_DGRAM, 0, &unix.SockaddrInet6{Addr: lo6, Port: 5353}, nil, false)
	o.socket(unix.AF_INET6, unix.SOCK_DGRAM, 0, &unix.SockaddrInet6{Addr: lo6, Port: 40005}, &unix.SockaddrInet6{Addr: lo6, Port: 5353}, false)
	o.socket(unix.AF_INET, unix.SOCK_DGRAM, 0, nil, nil, false)
	o.socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_ICMP, nil, nil, false)
	o.socket(unix.AF_INET, unix.SOCK_RAW, 252, &unix.SockaddrInet4{Addr: lo}, &unix.SockaddrInet4{Addr: lo}, false)
	o.socket(unix.AF_INET6, unix.SOCK_RAW, unix.IPPROTO_ICMPV6, nil, nil, false)
	o.socket(unix.AF_INET, unix.SOCK_DGRAM, unix.IPPROTO_ICMP, &unix.SockaddrInet4{Addr: lo, Port: 77}, nil, false)
	o.socket(unix.AF_INET6, unix.SOCK_DGRAM, unix.IPPROTO_ICMPV6, &unix.SockaddrInet6{Addr: lo6, Port: 78}, nil, false)
	// The protocol of a packet socket is in the order of the network.
	o.socket(unix.AF_PACKET, unix.SOCK_RAW, 0x0300, nil, nil, false)
	o.socket(unix.AF_PACKET, unix.SOCK_DGRAM, 0x0008, &unix.SockaddrLinklayer{Protocol: 0x0008, Ifindex: 1}, nil, false)
	o.socket(unix.AF_NETLINK, unix.SOCK_RAW, unix.NETLINK_ROUTE, nil, nil, false)
	o.socket(unix.AF_NETLINK, unix.SOCK_RAW, unix.NETLINK_KOBJECT_UEVENT, &unix.SockaddrNetlink{Pid: 99, Groups: 3}, nil, false)

	for i, lock := range []unix.Flock_t{{Type: unix.F_WRLCK}, {Type: unix.F_RDLCK}, {Type: unix.F_WRLCK, Start: 2, Len: 3}, {Type: unix.F_RDLCK, Len: 4}} {
		fd := o.file(fmt.Sprintf("lock%d", i), rw|create, 10)
		if o.err == nil {
			o.err = unix.FcntlFlock(uintptr(fd), unix.F_SETLK, &lock)
		}
	}
	for i, how := range []int{unix.LOCK_EX, unix.LOCK_SH} {
		fd := o.file(fmt.Sprintf("flock%d", i), rw|create, 0)
		if o.err == nil {
			o.err = unix.Flock(fd, how)
		}
	}
	fd := o.file("leased", unix.O_RDONLY|create, 0)
	if o.err == nil {
		_, err := unix.FcntlInt(uintptr(fd), unix.F_SETLEASE, unix.F_RDLCK)
		o.do("lease", err)
	}
	o.file("link", unix.O_PATH|unix.O_NOFOLLOW, 0)
	o.file("other/mf", rw|create, 2)
	o.file("/proc/self/ns/net", unix.O_RDONLY, 0)
	o.file("/proc/self/status", unix.O_RDONLY, 0)
	fd = o.file("reg", rw|unix.O_SYNC, 0)
	if o.err == nil {
		o.err = unix.Dup2(fd, 300)
	}
	if o.err == nil {
		o.put(mqueue("queue", rw|create))
		o.put(mqueue("queue", unix.O_WRONLY))
	}
	tty := o.file("pts/ptmx", rw|unix.O_NOCTTY, 0)
	if o.err == nil {
		o.do("ptmx", unix.IoctlSetPointerInt(tty, unix.TIOCSPTLCK, 0))
	}
	o.file("pts/0", rw|unix.O_NOCTTY, 0)
	for _, name := range []string{"tun7", ""} {
		fd := o.file("/dev/net/tun", rw, 0)
		if o.err == nil && name != "" {
			o.do("tun", tunIface(fd, name))
		}
	}
	for i, name := range []string{"mapped", "mapped", "mapgone"} {
		fd := o.file(name, rw|create, 8192)
		if o.err == nil {
			_, o.err = unix.Mmap(fd, 0, 8192, unix.PROT_READ, []int{unix.MAP_SHARED, unix.MAP_PRIVATE, unix.MAP_SHARED}[i])
		}
		_ = unix.Close(fd)
	}
	if err := errors.Join(o.err, os.Remove("gone"), os.Remove("mapgone")); err != nil {
		return err
	}
	// The child has one end of the pipes and the pairs.
	c := exec.Command(sceneRoot + "/prog")
	c.Env = childEnv("child")
	for _, fd := range []int{w, e, pair, tty} {
		n, err := unix.Dup(fd)
		if err != nil {
			return err
		}
		c.ExtraFiles = append(c.ExtraFiles, os.NewFile(uintptr(n), "end"))
	}
	stop, _, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	pid := c.Process.Pid
	o.put(unix.PidfdOpen(pid, 0))
	for _, f := range c.ExtraFiles {
		f.Close()
	}
	if o.err != nil {
		return o.err
	}
	return wait("wo r\x01ld", pid)
}

// playChild is the process that shares files with the first one. One of its
// threads waits for files.
func playChild() error {
	go func() {
		runtime.LockOSThread()
		_ = os.WriteFile(fmt.Sprintf("/proc/self/task/%d/comm", unix.Gettid()), []byte("waiter"), 0)
		// The descriptor 4 is an eventfd that stays empty.
		for {
			_, _ = unix.Poll([]unix.PollFd{{Fd: 4, Events: unix.POLLIN}, {Fd: 5, Events: unix.POLLPRI}}, -1)
		}
	}()
	time.Sleep(50 * time.Millisecond)
	return wait("a long (name) x", 0)
}

// childEnv returns the environment of a process of the scene.
func childEnv(role string) []string {
	return []string{roleVar + "=" + role, "GOMAXPROCS=1", "GOGC=off", "GODEBUG=containermaxprocs=0,updatemaxprocs=0", "PATH=" + os.Getenv("PATH")}
}

// start starts a process of the scene, and waits until it is ready. child is
// the process that it started itself.
func start(c *exec.Cmd) (stop func(), child int, err error) {
	w, err := c.StdinPipe()
	if err != nil {
		return nil, 0, err
	}
	r, err := c.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		return nil, 0, err
	}
	if _, err := fmt.Fscanf(r, "ready %d\n", &child); err != nil {
		return nil, 0, fmt.Errorf("starting a process: %w", err)
	}
	return func() { _ = w.Close(); _ = c.Wait() }, child, nil
}

// playScene makes the scene in the namespaces of this process: its files, and
// its processes. Then it runs each command line under both programs.
func playScene() error {
	dir := os.Getenv(dirVar)
	mount := func(source, target, kind string, flags uintptr, data string) error {
		if err := unix.Mount(source, target, kind, flags, data); err != nil {
			return fmt.Errorf("mounting %s: %w", target, err)
		}
		return nil
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	if out, err := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		return fmt.Errorf("ip: %w: %s", err, out)
	}
	if err := os.WriteFile("/proc/sys/net/ipv4/ping_group_range", []byte("0 0"), 0); err != nil {
		return err
	}
	self, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return err
	}
	if err := errors.Join(
		mount("tmpfs", sceneRoot, "tmpfs", 0, ""),
		os.MkdirAll(sceneDir+"/sub/deep", 0o755), os.WriteFile(sceneRoot+"/prog", self, 0o755), os.Mkdir(sceneDir+"/other", 0o755), os.Mkdir(sceneDir+"/pts", 0o755),
		mount("other", sceneDir+"/other", "tmpfs", 0, ""),
		mount("devpts", sceneDir+"/pts", "devpts", 0, "newinstance,ptmxmode=0666"),
		unix.Mkfifo(sceneDir+"/fifo", 0o644), os.Symlink("sub", sceneDir+"/link"), os.WriteFile(sceneDir+"/sub/f", []byte("abc"), 0o644),
	); err != nil {
		return err
	}
	c := exec.Command(sceneRoot + "/prog")
	c.Env, c.Dir = childEnv("main"), sceneDir
	stop, child, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	return runCases(dir, [2]int{c.Process.Pid, child})
}

// enter starts the test program as the scene in namespaces of its own, with
// the folder dir for its files. It skips the test when the system makes no
// namespace.
func enter(t *testing.T, dir string) {
	t.Helper()
	args := []string{"--kill-child", "-Urpfnmi", "--mount-proc"}
	if out, err := exec.Command("unshare", append(args, "true")...).CombinedOutput(); err != nil {
		t.Skipf("no namespace: %v: %s", err, out)
	}
	c := exec.CommandContext(t.Context(), "unshare", append(args, os.Args[0])...)
	c.WaitDelay = 5 * time.Second
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	c.Env = []string{roleVar + "=scene", dirVar + "=" + dir, "PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8"}
	if out, err := c.CombinedOutput(); err != nil {
		if strings.Contains(string(out), "mounting") {
			t.Skipf("the namespace makes no mounts: %s", out)
		}
		t.Fatalf("the scene: %v: %.2000s", err, out)
	}
}
