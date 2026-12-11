// Command hail is a shell in pure Go that runs bash scripts.
//
// The command is the package app, which another module can import to build
// hail with commands of its own (W86).
package main

import "github.com/xo/hail/app"

func main() {
	app.Main()
}
