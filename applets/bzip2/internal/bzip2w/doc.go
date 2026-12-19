// Copyright 2015, Joe Tsai. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE.md file.

// Package bzip2w writes the BZip2 compressed data format.
//
// This package is a copy of the writer of the package bzip2 of
// github.com/dsnet/compress, at commit 39efe44ab707 of 2023-09-04
// (39efe44ab707ffd2c1ef32cc7dbebfe584718686), by Joe Tsai, under the BSD
// license in the file LICENSE.md of this folder. That module is not
// maintained, and its only tag is from 2019. The maintainer of hail
// decided on 2026-12-19 that hail keeps only the writer here, and does not
// follow the new commits of dsnet (W156). The applet bzip2 reads with the
// package compress/bzip2 of Go.
//
// The copy holds the writer, the Burrows-Wheeler transform with the suffix
// array of SA-IS, the move-to-front transform with RLE2, RLE1, the prefix
// encoder and the CRC. It joins the parts of the packages internal,
// internal/errors, internal/prefix and bzip2/internal/sais of dsnet that
// the writer uses into this one package, and changes their names so that
// they do not collide. It leaves out the reader, every decoder, the
// generator of the suffix array, the files of the build tags debug and
// gofuzz, and the tests that need the reader. Each other change of hail
// has a comment that starts with "hail:".
//
// Canonical C implementation:
//
//	http://bzip.org
//
// Unofficial format specification:
//
//	https://github.com/dsnet/compress/blob/master/doc/bzip2-format.pdf
package bzip2w
