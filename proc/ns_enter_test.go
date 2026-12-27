package proc

import (
	"errors"
	"os"
	"reflect"
	"testing"
)

// TestEnterArgs tests that the request for namespaces to enter reaches a starter.
func TestEnterArgs(t *testing.T) {
	f := os.Stdin
	ns := &Namespaces{SetGID: true, GID: 7, SetUID: true, UID: 5, KeepCaps: true, Enter: &Enter{
		Spaces: []EnterSpace{{f, cloneNewUser}, {f, cloneNewPID | cloneNewNS}}, EarlyGroups: true, LooseGroups: true,
		Root: f, Dir: f, Cgroup: f, OpenDir: true, DirPath: "a=b", Fork: true, Owner: f, OwnerUID: true, OwnerGID: true,
	}}
	args, files := enterArgs(ns)
	st, err := parseStarter(append(args, "--", "true", "true"))
	if err != nil {
		t.Fatal(err)
	}
	want := *ns
	want.Enter = &Enter{Spaces: []EnterSpace{{nil, cloneNewUser}, {nil, cloneNewPID | cloneNewNS}}, EarlyGroups: true, LooseGroups: true, OpenDir: true, DirPath: "a=b", Fork: true, OwnerUID: true, OwnerGID: true}
	if !reflect.DeepEqual(st.ns, want) {
		t.Errorf("parseStarter(%q) = %+v, want %+v", args, st.ns, want)
	}
	if want := []string{"cgroup", "root", "dir", "owner"}; !reflect.DeepEqual(st.enterFiles, want) || len(files) != 6 {
		t.Errorf("the files are %q and %d, want %q and 6", st.enterFiles, len(files), want)
	}
	for _, bad := range [][]string{{"nsenter=1", "nsspace=x"}, {"nsenter=1", "nsopt=x"}, {"nsspace=1"}, {"nsfile=root"}} {
		if _, err := parseStarter(append(bad, "--", "true", "true")); err == nil {
			t.Errorf("parseStarter accepted %q", bad)
		}
	}
}

// TestCheckEnter tests what a child that enters namespaces cannot have.
func TestCheckEnter(t *testing.T) {
	e := &Enter{}
	for _, attr := range []*Attr{
		{Setsid: true, Namespaces: &Namespaces{Enter: e}},
		{Setpgid: true, Namespaces: &Namespaces{Enter: e}},
		{Namespaces: &Namespaces{Enter: e, Clone: cloneNewUser}},
		{Namespaces: &Namespaces{Enter: e, UIDMap: []IDMap{{0, 1, 1}}}},
		{Namespaces: &Namespaces{Enter: &Enter{Spaces: make([]EnterSpace, maxSpaces+1)}}},
	} {
		if err := checkEnter(attr); err == nil {
			t.Errorf("checkEnter accepted %+v", attr.Namespaces)
		}
	}
	if err := checkEnter(&Attr{Setsid: true}); err != nil {
		t.Error(err)
	}
	if err := checkNamespaces(&Namespaces{Enter: e}); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		t.Error(err)
	}
}
