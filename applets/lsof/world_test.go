//go:build linux && !tinygo

package lsof

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applets/internal/openfiles/tapes"
	"golang.org/x/sys/unix"
)

// roleVar tells the test program which part of the scene it plays, instead of
// the tests.
const roleVar = "HAIL_LSOF_ROLE"

// dirVar names the folder for the results of the scene.
const dirVar = "HAIL_LSOF_DIR"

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
		err = wait("a long (name) x")
	case "applet":
		err = playApplet(os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	os.Exit(0)
}

// wait takes the name comm, says that the process is ready, and waits for the
// end of its input.
func wait(comm string) error {
	if err := os.WriteFile("/proc/self/comm", []byte(comm), 0); err != nil {
		return err
	}
	fmt.Println("ready")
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
		o.err = unix.Bind(fd, local)
	}
	if o.err == nil && listen {
		o.err = unix.Listen(fd, 5)
	}
	if o.err == nil && peer != nil {
		o.err = unix.Connect(fd, peer)
	}
	if o.err != nil {
		o.err = fmt.Errorf("the socket %d: %w", fd, o.err)
	}
	return fd
}

// accept takes a connection of the listener fd.
func (o *opener) accept(fd int) {
	if o.err == nil {
		c, _, err := unix.Accept(fd)
		o.put(c, err)
	}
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
	o.put(p[1], err)
	o.file("/dev/null", rw, 0)
	o.file("/dev/zero", unix.O_RDONLY, 0)
	o.file("bad\tn\x01a\x1bme\xff é \\x", unix.O_WRONLY|create, 0)
	o.put(unix.MemfdCreate("mymem", 0))
	e := o.put(unix.Eventfd(0, 0))
	ep := o.put(unix.EpollCreate1(0))
	for _, fd := range []int{r, e} {
		if err := unix.EpollCtl(ep, unix.EPOLL_CTL_ADD, fd, &unix.EpollEvent{Events: unix.EPOLLIN, Fd: int32(fd)}); err != nil {
			return errors.Join(o.err, err)
		}
	}
	o.put(unix.InotifyInit1(0))
	o.put(unix.Signalfd(-1, &unix.Sigset_t{}, 0))
	o.put(unix.TimerfdCreate(unix.CLOCK_MONOTONIC, 0))
	o.put(unix.PidfdOpen(os.Getpid(), 0))

	sp, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	o.put(sp[0], err)
	o.put(sp[1], err)
	o.socket(unix.AF_UNIX, unix.SOCK_STREAM, 0, &unix.SockaddrUnix{Name: sceneDir + "/usock"}, nil, true)
	o.socket(unix.AF_UNIX, unix.SOCK_DGRAM, 0, &unix.SockaddrUnix{Name: "@abs"}, nil, false)
	o.socket(unix.AF_UNIX, unix.SOCK_STREAM, 0, nil, nil, false)
	lo, lo6 := [4]byte{127, 0, 0, 1}, [16]byte{15: 1}
	ssh := &unix.SockaddrInet4{Addr: lo, Port: 22}
	l := o.socket(unix.AF_INET, unix.SOCK_STREAM, 0, ssh, nil, true)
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
	o.socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_ICMP, nil, nil, false)
	o.socket(unix.AF_INET6, unix.SOCK_RAW, unix.IPPROTO_ICMPV6, nil, nil, false)
	// The protocol of a packet socket is in the order of the network.
	o.socket(unix.AF_PACKET, unix.SOCK_RAW, 0x0300, nil, nil, false)
	o.socket(unix.AF_PACKET, unix.SOCK_DGRAM, 0x0008, nil, nil, false)
	o.socket(unix.AF_NETLINK, unix.SOCK_RAW, unix.NETLINK_ROUTE, nil, nil, false)
	o.socket(unix.AF_NETLINK, unix.SOCK_RAW, unix.NETLINK_KOBJECT_UEVENT, nil, nil, false)

	for i, lock := range []unix.Flock_t{{Type: unix.F_WRLCK}, {Type: unix.F_RDLCK}, {Type: unix.F_WRLCK, Start: 2, Len: 3}, {Type: unix.F_RDLCK, Len: 4}} {
		fd := o.file(fmt.Sprintf("lock%d", i), rw|create, 10)
		if o.err == nil {
			o.err = unix.FcntlFlock(uintptr(fd), unix.F_SETLK, &lock)
		}
	}
	fd := o.file("flock", rw|create, 0)
	if o.err == nil {
		o.err = unix.Flock(fd, unix.LOCK_EX)
	}
	o.file("link", unix.O_PATH|unix.O_NOFOLLOW, 0)
	o.file("other/mf", rw|create, 2)
	o.file("/proc/self/ns/net", unix.O_RDONLY, 0)
	fd = o.file("reg", rw|unix.O_SYNC, 0)
	if o.err == nil {
		o.err = unix.Dup2(fd, 300)
	}
	for _, name := range []string{"mapped", "mapgone"} {
		fd := o.file(name, rw|create, 8192)
		if o.err == nil {
			_, o.err = unix.Mmap(fd, 0, 8192, unix.PROT_READ, unix.MAP_SHARED)
		}
		_ = unix.Close(fd)
	}
	if err := errors.Join(o.err, os.Remove("gone"), os.Remove("mapgone")); err != nil {
		return err
	}
	return wait("wo r\x01ld")
}

// playScene makes the scene in the namespaces of this process: its files, and
// its processes. Then it runs each command line under both programs.
func playScene() error {
	dir := os.Getenv(dirVar)
	mount := func(source, target, kind string, flags uintptr) error {
		if err := unix.Mount(source, target, kind, flags, ""); err != nil {
			return fmt.Errorf("mounting %s: %w", target, err)
		}
		return nil
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	if err := errors.Join(
		mount(filepath.Join(dir, "hosts"), "/etc/hosts", "", unix.MS_BIND),
		mount(filepath.Join(dir, "services"), "/etc/services", "", unix.MS_BIND),
	); err != nil {
		return err
	}
	if out, err := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		return fmt.Errorf("ip: %w: %s", err, out)
	}
	self, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return err
	}
	if err := errors.Join(
		mount("tmpfs", sceneRoot, "tmpfs", 0),
		os.MkdirAll(sceneDir+"/sub/deep", 0o755), os.WriteFile(sceneRoot+"/prog", self, 0o755), os.Mkdir(sceneDir+"/other", 0o755),
		mount("other", sceneDir+"/other", "tmpfs", 0),
		unix.Mkfifo(sceneDir+"/fifo", 0o644), os.Symlink("sub", sceneDir+"/link"), os.WriteFile(sceneDir+"/sub/f", []byte("abc"), 0o644),
	); err != nil {
		return err
	}
	start := func(role string) (stop func(), pid int, err error) {
		c := exec.Command(sceneRoot + "/prog")
		c.Env = []string{roleVar + "=" + role, "GOMAXPROCS=1", "GOGC=off", "GODEBUG=containermaxprocs=0,updatemaxprocs=0", "PATH=" + os.Getenv("PATH")}
		c.Dir = sceneDir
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
		b := make([]byte, 6)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, 0, fmt.Errorf("starting the process %s: %w", role, err)
		}
		return func() { _ = w.Close(); _ = c.Wait() }, c.Process.Pid, nil
	}
	var pids [2]int
	for i, role := range []string{"main", "child"} {
		stop, pid, err := start(role)
		if err != nil {
			return err
		}
		defer stop()
		pids[i] = pid
	}
	return runCases(dir, pids)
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
	for name, text := range map[string]string{"hosts": tapes.Hosts, "services": tapes.Services} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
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
