package except

import "os"

// Leave ends the process, which no exception allows here.
func Leave() {
	os.Exit(1)     // want `os.Exit: .*\(exit, D49\)`
	go func() {}() // want `go statement: .*\(go, D49\)`
}
