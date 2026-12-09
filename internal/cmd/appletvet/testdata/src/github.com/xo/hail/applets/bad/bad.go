// Package bad breaks each rule of appletvet once or more.
package bad

import (
	"flag" // want `import "flag": an applet never parses with the package flag.*\(flag, D49\)`
	"fmt"
	"log"       // want `import "log": .*\(stdio, D49\)`
	"math/rand" // want `import "math/rand": .*\(state, D56\)`
	"os"
	"os/exec"   // want `import "os/exec": .*\(exec, D57, AGENTS.md rule 14\)`
	"os/signal" // want `import "os/signal": .*\(signal, D49\)`
	"syscall"
	"text/template" // want `import "text/template": .*\(import, D56\)`
	"time"
	"unsafe" // want `import "unsafe": .*\(unsafe, D56\)`

	"github.com/xo/hail/applets/other"
	"github.com/xo/hail/proc"
	"github.com/xo/ox"
	"golang.org/x/sys/unix"
)

var (
	_ = flag.Parse
	_ = log.Print
	_ = rand.Int
	_ = exec.Command
	_ = signal.Notify
	_ = template.New
	_ = unsafe.Sizeof(0)
)

//go:linkname nanotime runtime.nanotime // want `go:linkname: .*\(linkname, D56\)`
func nanotime() int64

var (
	counter int
	table   = map[string]int{}
	list    []int
	ch      = make(chan int, 1)
	file    *os.File
	mu      struct{ v lock }
	cell    lock
)

// lock has a method with a pointer receiver.
type lock struct{ n int }

func (l *lock) Lock() { l.n++ }

// hook runs after init, so its write is a write to the state.
var hook = func() {
	counter = 2 // want `write to the package variable counter: .*\(state, D56\)`
}

// Calls makes the calls that an applet never makes.
func Calls() {
	os.Exit(1)                      // want `os.Exit: an applet never ends the process.*\(exit, D49\)`
	fmt.Println("x")                // want `fmt.Println: .*\(stdio, D49\)`
	_ = os.Stdout                   // want `os.Stdout: .*\(stdio, D49\)`
	println("x")                    // want `println: .*\(stdio, D49\)`
	_ = os.Getenv("HOME")           // want `os.Getenv: .*\(env, D49\)`
	_ = os.Setenv("A", "B")         // want `os.Setenv: .*\(env, D49\)`
	_, _ = os.Getwd()               // want `os.Getwd: .*\(dir, D49, D7\)`
	_ = os.Chdir("/")               // want `os.Chdir: .*\(dir, D49, D7\)`
	_ = file.Chdir()                // want `\(\*os.File\).Chdir: .*\(dir, D49, D7\)`
	_, _ = os.Open("x")             // want `os.Open: .*\(files, D23, AGENTS.md rule 12\)`
	_, _ = os.ReadFile("x")         // want `os.ReadFile: .*\(files, D23, AGENTS.md rule 12\)`
	_ = os.Getpid()                 // want `os.Getpid: .*\(process, D49\)`
	_ = syscall.Umask(0)            // want `syscall.Umask: .*\(umask, D49, D7\)`
	_ = syscall.Setuid(0)           // want `syscall.Setuid: .*\(privilege, D49\)`
	_ = syscall.Kill(1, 9)          // want `syscall.Kill: .*\(system, D49\)`
	_ = unix.Chroot("/")            // want `golang.org/x/sys/unix.Chroot: .*\(privilege, D49\)`
	_ = unix.Kill(1, 9)             // want `golang.org/x/sys/unix.Kill: .*\(system, D49\)`
	_ = proc.Start(nil)             // want `github.com/xo/hail/proc.Start: .*\(exec, D57, AGENTS.md rule 14\)`
	_, _ = os.FindProcess(1)        // want `os.FindProcess: .*\(exec, D57, AGENTS.md rule 14\)`
	_ = time.Now()                  // want `time.Now: .*\(clock, D49\)`
	time.Sleep(time.Second)         // want `time.Sleep: .*\(clock, D49\)`
	_, _ = time.LoadLocation("UTC") // want `time.LoadLocation: .*\(clock, D49\)`
	ox.Run()                        // want `github.com/xo/ox.Run: .*\(process, D49\)`
	go Calls()                      // want `go statement: an applet starts a goroutine only through applet.Go.*\(go, D49\)`
}

// Writes writes the state of the package after init.
func Writes() {
	counter++               // want `write to the package variable counter: .*\(state, D56\)`
	counter = 3             // want `write to the package variable counter: .*\(state, D56\)`
	table["a"] = 1          // want `write to the package variable table: .*\(state, D56\)`
	delete(table, "a")      // want `write to the package variable table: .*\(state, D56\)`
	list = append(list, 1)  // want `write to the package variable list: .*\(state, D56\)`
	copy(list, []int{2})    // want `write to the package variable list: .*\(state, D56\)`
	ch <- 1                 // want `write to the package variable ch: .*\(state, D56\)`
	mu.v.n = 1              // want `write to the package variable mu: .*\(state, D56\)`
	cell.Lock()             // want `write to the package variable cell: .*\(state, D56\)`
	_ = ox.Bind(&counter)   // want `write to the package variable counter: .*\(state, D56\)`
	other.Value = 1         // want `write to github.com/xo/hail/applets/other.Value: .*\(state, D56\)`
	os.Args = nil           // want `write to os.Args: .*\(state, D56\)` `os.Args: .*\(process, D49\)`
	for counter = range 3 { // want `write to the package variable counter: .*\(state, D56\)`
	}
}

// Register can run at any time, since another package can call it.
func Register(name string) {
	table[name] = 1 // want `write to the package variable table: .*\(state, D56\)`
}

func init() {
	fmt.Fprintln(os.Stderr, "x") // want `call of fmt.Fprintln in init: .*\(init, D56\)` `os.Stderr: .*\(stdio, D49\)`
	other.Value = 2              // want `write to github.com/xo/hail/applets/other.Value in init: .*\(init, D56\)`
	Register("b")
	go func() {}() // want `go statement: .*\(go, D49\)`
}
