// Package vfs is the interface through which hail reaches files (D23).
//
// # File systems
//
// A file system of hail is an [fs.FS] of the standard package io/fs. To read,
// hail uses io/fs as it is: [fs.Stat], [fs.ReadDir], [fs.ReadFile],
// [fs.ReadLink], [fs.Lstat] and [fs.Sub]. So any code that takes an [fs.FS]
// can read the files of hail.
//
// io/fs has no interface to write, create, remove or rename. This package adds
// small interfaces for them, in the style of io/fs: [OpenFileFS], [MkdirFS],
// [RemoveFS], [RenameFS], [SymlinkFS] and [AccessFS]. A file system gives each
// one or not. A function of the same name, such as [OpenFile] or [Mkdir],
// finds the interface with a type assertion, as [fs.ReadDir] finds
// [fs.ReadDirFS]. If the file system does not give it, the function fails
// with an [*fs.PathError] that wraps [errors.ErrUnsupported]. [OpenFile] can
// still open a file to read, and [Access] can still check the permission
// bits.
//
// A [File] is an [fs.File] that also takes writes. A backend can give more
// methods on its files, such as Seek, ReadAt and Fd.
//
// The mode that [OpenFile] and [Mkdir] take is the final mode. The umask is a
// field of the shell state (D7), and the interpreter applies it before it
// calls this package. No code in this package changes the umask of the
// process.
//
// # Paths and names
//
// The shell keeps each path as a string of the operating system: its working
// directory, $PWD, and the arguments of a command. An external command gets
// these strings as they are. This package turns a path into a file system and
// a name only when hail itself works on a file.
//
// On Windows, the shell keeps a path in the form of Git Bash, as in /c/x, and
// reads C:\x and C:/x too (D36). [OS] turns the form of the shell into the
// path of Windows, and [MSYS] holds the rules. The interpreter converts the
// paths that a program of Windows gets.
//
// A name of io/fs uses "/", and has no leading "/", no drive and no element
// "." or "..". The name of the root is ".". A path of the shell becomes a name
// in three steps:
//
//  1. [Abs] makes the path absolute with the working directory of the shell.
//     It does not clean the path.
//  2. A [Namespace] takes the volume of the absolute path, such as C: or
//     \\server\share on Windows, and selects the file system of that volume.
//     On other platforms the volume is empty and one file system holds every
//     path.
//  3. [Clean] turns the rest of the path into a name. It resolves ".." as the
//     kernel does, after each symbolic link is followed. A path without ".."
//     costs no system call.
//
// Clean drops a separator at the end of a path. A command that needs the path
// to name a directory checks that itself.
//
// # Backends
//
// [OS] returns the namespace of the files of the operating system. Its files
// are in the files os.go, os_access_*.go and os_mkfifo_*.go, which are the
// only files of hail that call the file functions of the os package.
// [NewMem] returns a file system in memory for tests. A later change adds a
// backend on the storage of the browser (W19).
package vfs
