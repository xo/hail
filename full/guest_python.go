// go-python does not build with TinyGo, and a guest needs a process of its
// own, which the browser does not give (D65).

//go:build (guest_python || guests) && !tinygo && !js && !wasip1

package main

import "github.com/xo/hail/full/guests/python"

func init() {
	guests = append(guests, python.Commands...)
}
