// go-perl does not build with TinyGo, and a guest needs a process of its
// own, which the browser does not give. go-perl v0.4.0 does not build for a
// target whose int has 32 bits, because a constant of 8 GB overflows it
// (D65).

//go:build (guest_perl || guests) && !tinygo && !js && !wasip1 && !386 && !arm && !mips && !mipsle

package main

import "github.com/xo/hail/full/guests/perl"

func init() {
	guests = append(guests, perl.Commands...)
}
