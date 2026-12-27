#!/bin/bash
# fetch-programs.sh fetches the programs written in bash whose own test
# suites internal/cmd/compat --program runs under bash and under hail:
#
#   contrib/fetch-programs.sh               # all of them
#   contrib/fetch-programs.sh bats git      # some of them
#
# Each program comes from the archive of a pinned release, whose SHA-256 is
# below. The script puts the archive and the program in /var/tmp/hail-suites,
# or in the folder that HAIL_SUITES names, outside the repository. The
# repository never holds a file of these programs, so that the license of
# hail stays clean, as for the tests of GNU bash (D8).
#
# The script builds git, which its tests need. The build runs the shell
# $DIR/git/hail-shell, a link that internal/cmd/compat points at bash or at
# hail before each run. For the build, it points at the pinned bash.
set -euo pipefail

root=${HAIL_SUITES:-/var/tmp/hail-suites}
bash53=${HAIL_BASH:-/var/tmp/hail-bash/bash-5.3.20/bash}

# The pins. internal/compat/programs.go names the same versions, and checks
# them before a run.
declare -A file url sum
file[bats]=bats-core-1.14.0.tar.gz
url[bats]=https://github.com/bats-core/bats-core/archive/refs/tags/v1.14.0.tar.gz
sum[bats]=bb537b70b15b732f6d8827dd6578e3d8ce166636ce1f18ea9a074184fcce9177
file[bash-completion]=bash-completion-2.19.0.tar.xz
url[bash-completion]=https://github.com/scop/bash-completion/releases/download/2.19.0/bash-completion-2.19.0.tar.xz
sum[bash-completion]=2cd4103fedb5ab801d5dcee45fecc894a5452a76c9d4986039692b2f8899829f
file[git]=git-2.98.0.tar.xz
url[git]=https://www.kernel.org/pub/software/scm/git/git-2.98.0.tar.xz
sum[git]=e47d8a27b093a7f1c3bb7dd0b11af9a9f187b14b62349033f45e7e3c7ad15725

# fetch downloads and unpacks the program $1 into $root/$1.
fetch() {
	local name=$1 archive
	archive=$root/${file[$name]}
	if [ ! -f "$archive" ]; then
		echo "fetching ${url[$name]}" >&2
		curl -fsSL -o "$archive.part" "${url[$name]}"
		mv "$archive.part" "$archive"
	fi
	echo "${sum[$name]}  $archive" | sha256sum -c --quiet - || {
		echo "error: $archive does not have the pinned SHA-256" >&2
		exit 1
	}
	if [ -e "$root/$name" ]; then
		echo "$root/$name is already there" >&2
		return
	fi
	mkdir "$root/$name.part"
	tar -xf "$archive" -C "$root/$name.part" --strip-components=1
	mv "$root/$name.part" "$root/$name"
}

# buildGit builds git in $root/git, with the shell of its scripts and its
# tests as the link hail-shell.
buildGit() {
	local dir=$root/git
	[ -x "$bash53" ] || {
		echo "error: $bash53 is not there. CONTRIBUTING.md says how to build it" >&2
		exit 1
	}
	ln -sfn "$bash53" "$dir/hail-shell"
	if [ -x "$dir/git" ]; then
		echo "$dir/git is already built" >&2
		return
	fi
	echo "building git in $dir" >&2
	make -C "$dir" -s -j"$(nproc)" SHELL_PATH="$dir/hail-shell" \
		NO_CURL=1 NO_TCLTK=1 NO_GETTEXT=1 NO_PYTHON=1 all
}

[ $# -gt 0 ] || set -- bats bash-completion git
mkdir -p "$root"
for name; do
	[ -n "${url[$name]:-}" ] || {
		echo "error: $name is not a program. Name bats, bash-completion or git" >&2
		exit 2
	}
	fetch "$name"
	if [ "$name" = git ]; then
		buildGit
	fi
done
