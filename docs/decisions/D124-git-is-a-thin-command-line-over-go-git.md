# D124. git is a thin command line over go-git

Status: Decided.

The maintainer decided on 2026-12-27 that hail does not get a full version of
Git. The applet `git` takes the library `github.com/go-git/go-git` as it is. The
purpose is a machine without git: check out the source of a project, and then
build it with the compiler of the system. The maintainer accepts go-git and its
modules as a dependency. W295 holds the work.

## The rules

The maintainer confirmed these rules on 2026-12-27.

1. The applet gets each command and option that a build or a script needs, also when
   go-git does not have it. The maintainer accepted this on 2026-12-27, in place of a
   rule that allowed only what go-git has. The section "What the applet gets" below
   says how to decide. Merge, rebase, stash and reftable stay out. A command or an
   option that is not there gives an error that says so, and a status that is not 0.
2. `go.mod` pins the version of go-git, which is v6.0.0-beta.2. A new version needs
   a run of all tests of the applet, and above all of the ones that attack it. The
   list of security advisories of go-git needs a look before each release of hail.
3. go-git reaches files through an adapter on `vfs`, connections through the part
   `Sockets` of the host and TLS through `inv.TLSClient` (D23, D49). `appletvet`
   refuses the functions of go-git that open files by themselves.
4. The applet runs as a process of its own (D52), with the field `process: true` of
   the manifest. go-git starts goroutines, and a panic in one of them ends the
   process. A large repository also needs memory that the shell then does not keep.
5. The applet starts no program that a repository or a configuration names. Hooks,
   filters, aliases, `core.sshCommand`, `core.fsmonitor`, pagers and helpers for
   credentials never run. Only the variables `GIT_SSH_COMMAND`, `GIT_SSH` and
   `GIT_ASKPASS` name a program, because the user sets them. It starts through the
   runner of the invocation.
6. `commit` and `push` stop when the repository has a hook for them. `--no-verify`
   goes on without the hook.
7. A checkout stops when it would write the pointer of a file of LFS in place of the
   file. It warns when `.gitattributes` asks for a form that go-git does not write.
8. `git --version` writes `git version 2.23.0 (hail VERSION, go-git VERSION)`.
   Scripts read the third word. Git 2.23 is the first version with `switch` and
   `restore`, which the applet has. From 2.25 on, scripts expect `sparse-checkout`.
   The applet has only its forms `disable` and `list`, which change nothing.
9. A build by TinyGo, the browser build and a build for WASI do not have the
   applet. The first has no TLS (D78). Each lists the name, and the command ends
   with the status 126.

## What the applet gets

A command or an option goes in when all of these are true:

- A program that people use calls it. Name the program in the change. A log of the
  calls of a real build is the best proof, and the documentation of a script counts too.
- The code is small, because go-git gives the objects, the references or the walk for it.
- A test compares its output and its status with those of Git. `TestScripts` in
  `applets/git/scripts_test.go` holds the calls of the scripts that we know. Add the new
  call there.
- It obeys the other rules on this page. Above all, it starts no program that a
  repository names.

When an option cannot give the answer of Git, it gives an error. The applet accepts an
option without an effect only when the result is correct anyway, such as
`clone --filter=blob:none`, which then gets every object.

These stay out, and only the maintainer can change that: merge, rebase, stash and
reftable. The code that go-git lacks for them is large, or a fault in it can lose work.
The same reason keeps out `cherry-pick`, `revert`, `worktree`, a real `sparse-checkout`,
`gc`, hooks and the program of LFS. A pull goes only forward.

The code comes from the manual of Git and from its answers, and never from its source
code, which is under the GPL.

## The writer of packs

The applet replaces one part of go-git, the writer of packs in
`applets/git/pack.go`. The one of v6.0.0-beta.2 reads the pack from a reader that
cannot seek, so its parser keeps the content of each object in memory until the pack
ends. A clone of lua, whose repository has 14 MB, used 412 MB. The writer of the
applet stores the pack first. It then reads the file, and holds only the objects that
the next delta needs. It uses the scanner, the deltas and the writers of indexes of
go-git. If go-git corrects this, the file can go.

## The setting core.symlinks

go-git v6.0.0-beta.2 does not know `core.symlinks`. Git for Windows sets it to `false`
and writes a plain file in place of each link. A repository that both use needs the
same from the applet, so the adapter on `vfs` does it (`applets/git/links.go`). It
writes the plain file, and then shows it to go-git as a link when the index says that
it is one. Git decides in the same way. The checks for a real link stay as they are: a
write never goes through one.

On Windows, the applet also reads the system file of Git for Windows when that is on
`PATH`. Its installer sets `core.autocrlf=true` there. Without the file, each text in a
clone by Git for Windows looks changed. The maintainer accepted this on 2026-12-27.

## The exception: describe

The maintainer agreed on 2026-12-27 to a small `git describe`, which go-git does not
have. The scripts of jq and fzf ask it for the version that they build. Without it,
`jq --version` had no number, and `make` of fzf stopped.

`applets/git/describe.go` uses the walk of `log`. It has `--tags`, `--always`,
`--abbrev`, `--dirty`, `--long`, `--exact-match`, `--match` and `--exclude`. Every
other option gives an error. It is written from the manual of Git and from the answers
of Git 2.98.0, and not from the code of Git. Git compares the tags as soon as it knows
ten of them, or all that exist. It can so miss a tag that is a little nearer, and the
applet gives the same answer.

## The commands for scripts and build tools

These came on 2026-12-27 (W300). go-git gives the objects and the references for them,
but it has none of the commands. They are written from the manual of Git and from the
answers of Git 2.98.0, and not from the code of Git.

| Command | Who calls it |
| --- | --- |
| `cat-file` | `go build` reads `go.mod` of a commit with `cat-file blob COMMIT:go.mod`. |
| `for-each-ref` | `go build` looks for the last tag before a commit with `--merged=COMMIT`. |
| `symbolic-ref` | The Makefile of fzf asks for the branch with `--short HEAD`. |
| `config` that writes | Scripts of CI run `config --global --add safe.directory DIR`. |
| `archive`, `merge-base` | `go` gets a module from its repository with `GOPROXY=direct`. |
| `show-ref` | ExternalProject of cmake, and pip |
| `update-index`, `diff-index`, `diff-files` | The version scripts of gnulib and of Linux |
| `diff-tree`, `rev-list --no-walk`, `log -m --raw` | The list of changes in Jenkins and in actions of GitHub |
| `ls-tree`, `check-attr`, `hash-object`, `update-ref` | setuptools-scm, and scripts of a release |
| `submodule foreach`, `submodule sync`, `sparse-checkout disable` | The action checkout of GitHub, and the runner of GitLab |
| `shortlog` | Scripts that thank the people of a release |

Without the first two, `go build` wrote `(devel)` as the version of a commit without a
tag.

The applet does not use `safe.directory`, because it has no check of the owner of a
repository. Rule 5 is what protects the user: no program runs that a repository names.
The value is for the other Git that can read the same file.

go-git writes a configuration only as a whole, and the comments are then gone. So
`applets/git/configfile.go` changes the text of the file in place. Before it renames the
new file, it reads the new text with the parser of go-git. The text must have the old
settings and the one change. If it does not, the file stays as it is.

go-git itself also stores a configuration, for example after `remote add` or
`submodule init`. The storage of the applet catches each of these calls in
`applets/git/configstore.go`. It compares the new configuration with the one in the file,
and writes only the settings that differ.

## Parts that replace those of go-git

| Part | Reason |
| --- | --- |
| `heads.go`, for `cat-file --batch` | go-git unpacks an object to learn its size, and opens the pack for each one. |
| `attrrules.go`, for `.gitattributes` | The one of go-git ends the program with a panic for a pattern such as `docs/`. |
| `renames.go`, for `diff`, `log` and `status` | go-git finds a rename only between two trees, and needs 60 percent in common. Git needs 50. |

## Version 6 and not version 5

| | v5.19.5 | v6.0.0-beta.2 |
| --- | --- | --- |
| Growth of hail | 3.8 MB | 5.1 MB |
| `status` on 60,000 files | 3.1 s | 2.0 s |
| `log` of one file | 13.5 s | 0.9 s |

Version 6 also brings fewer modules. All advisories that go-git had published on
2026-12-27 are corrected in v6.0.0-beta.2. The cost is that it is a beta: its API can
still change, and a correction can be on its main branch only. Rule 2 is for that
reason.

go-git and go-billy are under Apache-2.0. The project also has a command line,
`github.com/go-git/cli`. Its code is in a main package and in folders named
`internal`, so another module cannot import it. The applet uses nothing of it.

## The measurements

They are of 2026-12-27, on Linux on amd64, on a busy host. A local `git daemon`
served the repositories of redis and godot. Git is version 2.98.0. The times moved
with the load of the host.

| Clone | Applet | Git |
| --- | --- | --- |
| lua from GitHub, 14 MB, before `pack.go` | 4.2 s, 412 MB | 2.5 s, 21 MB |
| redis, 223 MB | 18.4 s, 82 MB | 10.2 s, 75 MB |
| godot, 1.3 GB | 176 s, 558 MB | 152 s, 623 MB |
| redis with `--depth 1` | 2.1 s, 39 MB | 1.4 s, 14 MB |
| godot with `--depth 1`, 84 MB | 38 s, 242 MB | 24 s, 162 MB |

A checkout is where a clone with `--depth 1` loses time. For the 84 MB of godot it
took 14 seconds of processor time, and that of Git 2.4. go-git writes one file at a
time. It inflates an object once to find its end and once to read it, with the
package `compress/flate`. It also computes each SHA-1 with a check for collisions.

hail without symbols grows from 97,935,520 to 102,318,240 bytes, which is 4,382,720
bytes. Its start did not become slower: the median of 150 starts was 19.1 ms before
and 18.5 ms after.
