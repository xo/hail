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
	want := Namespaces{Propagation: 0x84000, MountProc: "/proc", Root: "/r", Dir: "/d", SetGID: true, GID: 7, SetUID: true, UID: 5, Pdeathsig: 9}
	if !reflect.DeepEqual(st.ns, want) {
		t.Errorf("parseStarter(%q).ns = %+v, want %+v", args, st.ns, want)
	}
	sn := starterNamespaces(ns)
	if sn.Clone != cloneNewPID|cloneNewNS || sn.Unshare != 0 || sn.Root != "" || sn.MountProc != "" || sn.SetUID || sn.SetGID || sn.Pdeathsig != 0 {
		t.Errorf("starterNamespaces = %+v", sn)
	}
	// Without a propagation, a new mount namespace of Unshare is private.
	st, err = parseStarter(append(nsArgs(&Namespaces{Unshare: cloneNewNS, MountProc: "/p"}), "--", "/bin/true", "true"))
	if err != nil || st.ns.Propagation != msRec|msPrivate {
		t.Errorf("parseStarter: %+v %v", st.ns, err)
	}
	for _, bad := range []string{"nsuid=x", "nstime=5", "nstime=realtime:5", "nstime=boottime:x"} {
		if _, err := parseStarter([]string{bad, "--", "/bin/true", "true"}); err == nil {
			t.Errorf("parseStarter accepted %s", bad)
		}
	}
	// In a new user namespace, the starter gets its capabilities as
	// ambient ones, and no maps when hail writes them later.
	ns = &Namespaces{
		Clone: cloneNewUser, Unshare: cloneNewPID | cloneNewTime | cloneNewNS, KeepCaps: true, Pdeathsig: 15,
		UIDMap: []IDMap{{0, 100000, 9}}, Outer: &OuterMaps{UIDHelper: "/bin/newuidmap"},
		TimeOffsets: []TimeOffset{{"monotonic", -5}, {"boottime", 7}},
	}
	st, err = parseStarter(append(append([]string{"nswait"}, nsArgs(ns)...), "--", "/bin/true", "true"))
	if err != nil {
		t.Fatal(err)
	}
	want = Namespaces{Unshare: cloneNewPID | cloneNewTime, Propagation: msRec | msPrivate, KeepCaps: true, Pdeathsig: 15, TimeOffsets: ns.TimeOffsets}
	if !reflect.DeepEqual(st.ns, want) || !st.nsDrop {
		t.Errorf("parseStarter: %+v, drop %v, want %+v", st.ns, st.nsDrop, want)
	}
	sn = starterNamespaces(ns)
	if sn.Clone != cloneNewUser|cloneNewNS || sn.Unshare != 0 || sn.UIDMap != nil || sn.Outer != nil || !sn.KeepCaps || sn.Pdeathsig != 0 || sn.TimeOffsets != nil {
		t.Errorf("starterNamespaces = %+v", sn)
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
		{&Namespaces{Unshare: cloneNewTime, TimeOffsets: []TimeOffset{{"boottime", 5}}}, gcLinux},
		{&Namespaces{Clone: cloneNewUser, Outer: &OuterMaps{UIDHelper: "/bin/newuidmap"}}, gcLinux},
		{&Namespaces{Clone: cloneNewUser, Outer: &OuterMaps{DenySetgroups: true}}, gcLinux},
		// os/exec writes these maps when there is no starter, as root can.
		{&Namespaces{Clone: cloneNewUser, Outer: &OuterMaps{}, UIDMap: []IDMap{{0, 0, 9}}}, false},
	} {
		if got := nsStarter(&Attr{Namespaces: test.ns}); got != test.want {
			t.Errorf("nsStarter(%+v) = %v, want %v", test.ns, got, test.want)
		}
	}
	if !gcLinux {
		return
	}
	// A build by Go refuses each of these without a starter.
	for _, test := range []struct {
		ns   *Namespaces
		step NSStep
	}{
		{&Namespaces{Unshare: cloneNewNS, MountProc: "/proc"}, NSProcMount},
		{&Namespaces{Unshare: cloneNewNS, Propagation: msRec | 0x80000}, NSMount},
		{&Namespaces{Unshare: cloneNewTime, TimeOffsets: []TimeOffset{{"boottime", 5}}}, NSTime},
		{&Namespaces{Clone: cloneNewUser, Outer: &OuterMaps{UIDHelper: "/bin/newuidmap"}}, NSMaps},
	} {
		_, err := startStarter("/bin/true", []string{"true"}, &Attr{Namespaces: test.ns})
		var ne *NSError
		if !errors.As(err, &ne) || ne.Step != test.step || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("startStarter(%+v): %v", test.ns, err)
		}
	}
}
