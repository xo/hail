// Copyright 2016, Joe Tsai. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE.md file.

// hail: this file is errors.go of the package internal/errors of dsnet.
// The codes Deprecated and Corrupted, the methods and the functions that
// the writer does not use are gone. The names of the codes start with
// code, Panic is errPanic, Recover is errRecover, IsInvalid is isInvalid,
// and the type errWrap is panicWrap.

package bzip2w

import "strings"

// Package errors implements functions to manipulate compression errors.
//
// In idiomatic Go, it is an anti-pattern to use panics as a form of error
// reporting in the API. Instead, the expected way to transmit errors is by
// returning an error value. Unfortunately, the checking of "err != nil" in
// tight loops commonly found in compression causes non-negligible performance
// degradation. While this may not be idiomatic, the internal packages of this
// repository rely on panics as a normal means to convey errors. In order to
// ensure that these panics do not leak across the public API, the public
// packages must recover from these panics and present an error value.
//
// The Panic and Recover functions in this package provide a safe way to
// recover from errors only generated from within this repository.

const (
	// Unknown indicates that there is no classification for this error.
	codeUnknown = iota

	// Internal indicates that this error is due to an internal bug.
	// Users should file a issue report if this type of error is encountered.
	codeInternal

	// Invalid indicates that this error is due to the user misusing the API
	// and is indicative of a bug on the user's part.
	codeInvalid

	// Closed indicates that the handlers are closed.
	codeClosed
)

var codeMap = map[int]string{
	codeUnknown:  "unknown error",
	codeInternal: "internal error",
	codeInvalid:  "invalid argument",
	codeClosed:   "closed handler",
}

type Error struct {
	Code int    // The error type
	Pkg  string // Name of the package where the error originated
	Msg  string // Descriptive message about the error (optional)
}

func (e Error) Error() string {
	var ss []string
	for _, s := range []string{e.Pkg, codeMap[e.Code], e.Msg} {
		if s != "" {
			ss = append(ss, s)
		}
	}
	return strings.Join(ss, ": ")
}

func isInvalid(err error) bool { return isCode(err, codeInvalid) }

func isCode(err error, code int) bool {
	if cerr, ok := err.(Error); ok && cerr.Code == code {
		return true
	}
	return false
}

// panicWrap is used by errPanic and errRecover to ensure that only errors
// raised by errPanic are recovered by errRecover.
type panicWrap struct{ e *error }

func errRecover(err *error) {
	switch ex := recover().(type) {
	case nil:
		// Do nothing.
	case panicWrap:
		*err = *ex.e
	default:
		panic(ex)
	}
}

func errPanic(err error) {
	panic(panicWrap{&err})
}
