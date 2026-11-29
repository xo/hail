# D23. hail reaches files through an interface built on io/fs

Status: Decided.

The maintainer decided on 2026-11-28 that hail reaches files through types
and interfaces of its own, and that they build on the interfaces of the
standard package `io/fs` and stay compatible with them.

- A file system of hail is an `fs.FS`. Where it can, it also gives
  `fs.ReadDirFS`, `fs.ReadFileFS`, `fs.StatFS`, `fs.ReadLinkFS` and
  `fs.SubFS`, so that any code that takes an `fs.FS` can read it.
- A file that hail opens is an `fs.File`, and `fs.ReadDirFile` for a
  directory.
- `io/fs` has no interface to write, create, remove or rename. hail adds
  interfaces for these, in the same style: small interfaces that a file system
  can give or not give, found with a type assertion, as `io/fs` finds
  `fs.ReadDirFS`.

One implementation sits on the `os` package. One sits on the storage of the
browser. A test can use one in memory. This fits D7, where the directory is a
field of the shell state and no code calls `os.Chdir`.

Astra and DeepSeek proposed an interface of this kind on 2026-11-28, over a
shim for `globalThis.fs`. A build of TinyGo in the browser has no other way to
reach files (D22).

`io/fs` names a file with a path that uses `/` and has no leading `/` and no
drive letter. A shell names a file with an absolute path, a relative path, or
on Windows a path with a drive. How hail turns the path of a shell into the
name for a file system is part of the design of W21.
