package proc

import (
	"errors"
	"reflect"
	"runtime"
	"testing"
)

// TestStarterNS tests that the arguments of the steps of namespaces reach
// a starter, and that the starter itself starts without them.
func TestStarterNS(t *testing.T) {
	ns := &Namespaces{
		Clone: cloneNewPID, Unshare: cloneNewNS, Propagation: 0x84000, MountProc: "/proc",
		Root: "/r", Dir: "/d", SetGID: true, GID: 7, SetUID: true, UID: 5, Pdeathsig: 9,
	}
	args := append(nsArgs(ns), "--", "/bin/true", "true")
	st, err := parseStarter(args)
	if err != nil {
		t.Fatal(err)
	}
	want := Namespaces{Propagation: 0x84000, MountProc: "/proc", Root: "/r", Dir: "/d", SetGID: true, GID: 7, SetUID: true, UID: 5}
	if !reflect.DeepEqual(st.ns, want) {
		t.Errorf("parseStarter(%q).ns = %+v, want %+v", args, st.ns, want)
	}
	sn := starterNamespaces(ns)
	if sn.Clone != cloneNewPID|cloneNewNS || sn.Unshare != 0 || sn.Root != "" || sn.MountProc != "" || sn.SetUID || sn.SetGID || sn.Pdeathsig != 9 {
		t.Errorf("starterNamespaces = %+v", sn)
	}
	// Without a propagation, a new mount namespace of Unshare is private.
	st, err = parseStarter(append(nsArgs(&Namespaces{Unshare: cloneNewNS, MountProc: "/p"}), "--", "/bin/true", "true"))
	if err != nil || st.ns.Propagation != msRec|msPrivate {
		t.Errorf("parseStarter: %+v %v", st.ns, err)
	}
	if _, err := parseStarter([]string{"nsuid=x", "--", "/bin/true", "true"}); err == nil {
		t.Error("parseStarter accepted nsuid=x")
	}
}

// TestNSStarter tests which namespaces need a starter.
func TestNSStarter(t *testing.T) {
	gcLinux := runtime.Compiler == "gc" && runtime.GOOS == "linux"
	for _, test := range []struct {
		ns   *Namespaces
		want bool
	}{
		{nil, false},
		{&Namespaces{Unshare: cloneNewNS}, false},
		{&Namespaces{Unshare: cloneNewNS, Propagation: msRec | msPrivate}, false},
		{&Namespaces{Unshare: cloneNewNS, Propagation: msRec | 0x80000}, gcLinux},
		{&Namespaces{Unshare: cloneNewNS, MountProc: "/proc"}, gcLinux},
	} {
		if got := nsStarter(test.ns); got != test.want {
			t.Errorf("nsStarter(%+v) = %v, want %v", test.ns, got, test.want)
		}
	}
	if !gcLinux {
		return
	}
	// A build by Go refuses a starter after unshare(CLONE_NEWPID), and
	// a mount of proc without a starter.
	for _, attr := range []*Attr{
		{Namespaces: &Namespaces{Unshare: cloneNewNS | cloneNewPID, MountProc: "/proc"}, Starter: "/hail"},
		{Namespaces: &Namespaces{Unshare: cloneNewNS, MountProc: "/proc"}},
	} {
		_, err := startStarter("/bin/true", []string{"true"}, attr)
		var ne *NSError
		if !errors.As(err, &ne) || ne.Step != NSProcMount || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("startStarter(%+v): %v", attr.Namespaces, err)
		}
	}
}
