// Package good keeps every rule of appletvet.
package good

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/other"
	"github.com/xo/hail/proc"
	"golang.org/x/sys/unix"
)

// registry holds what the init functions add.
var registry = map[string]int{}

// names holds the names of registry, in order.
var names []string

// add adds name to registry. Only init calls it, so its writes are part
// of init.
func add(name string, n int) {
	registry[name] = n
	names = append(names, name)
}

// sortNames sorts names, at init.
func sortNames() {
	slices.Sort(names)
}

func init() {
	add("a", 1)
	add("b", 2)
	sortNames()
	slices.Reverse(names)
}

// computed gets its value from a function literal that runs at init.
var computed = func() int {
	names = append(names, "c")
	return len(names)
}()

// table is a table that the package reads and never writes.
var table = [...]struct{ name string }{{"x"}, {"y"}}

// Find returns a pointer into table. The analyzer does not follow it.
func Find(name string) *struct{ name string } {
	for i := range table {
		if table[i].name == name {
			return &table[i]
		}
	}
	return nil
}

// Lookup reads the state of the package.
func Lookup(name string) int {
	return registry[name] + computed + other.Value
}

// Uses makes calls that an applet may make.
func Uses(w io.Writer) error {
	fmt.Fprintln(w, strings.ToUpper("x"))
	_ = os.SameFile(nil, nil)
	_ = os.ErrNotExist
	_ = os.O_RDONLY | os.O_CREATE
	_ = unix.Getpagesize()
	_ = unix.ENOENT
	_ = syscall.Signal(9)
	_ = syscall.ENOENT
	_ = time.Unix(0, 0).In(time.UTC)
	_ = proc.Attr{Dir: "/"}
	_ = proc.SettingRoot
	var local int
	local++
	t := applet.Go(func() { local++ })
	return errors.Join(t.Wait())
}

// otherSystem is plain code that only a build for another system calls. It
// makes calls, and no init function reaches it.
func otherSystem(w io.Writer) {
	otherLine(w)
}

// otherLine is code that only otherSystem calls.
func otherLine(w io.Writer) {
	fmt.Fprintln(w, "x")
}
