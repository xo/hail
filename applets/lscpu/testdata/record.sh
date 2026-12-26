#!/bin/sh
# record.sh writes the answers of lscpu of util-linux 2.42.4 to the flags in
# cases.txt, for each tree of this folder, into the folder golden:
#
#   sh applets/lscpu/testdata/record.sh
#
# A tree holds the files of a system. A line "PATH: TEXT" is a file with one
# line. A line "-- PATH --" starts a file that goes to the end of the tree.
# The first line of an answer comes from uname, so record on x86-64.
set -eu
cd "$(dirname "$0")"
case $(lscpu -V) in
"lscpu from util-linux 2.42.4") ;;
*)
	echo "record.sh: lscpu is not that of util-linux 2.42.4" >&2
	exit 1
	;;
esac
[ "$(uname -m)" = x86_64 ]
work=$(mktemp -d /var/tmp/lscpu-golden.XXXXXX)
trap 'rm -rf "$work"' EXIT
for tree in *.tree; do
	name=${tree%.tree}
	mkdir "$work/$name"
	awk -v root="$work/$name/" '
		function create(path) {
			dir = root path
			sub(/\/[^\/]*$/, "", dir)
			if (!(dir in made)) {
				system("mkdir -p \"" dir "\"")
				made[dir] = 1
			}
			return root path
		}
		file != "" { print > file; next }
		/^#/ { next }
		/^-- .* --$/ { file = create($2); printf "" > file; next }
		{
			i = index($0, ": ")
			out = create(substr($0, 1, i - 1))
			print substr($0, i + 2) > out
			close(out)
		}' "$tree"
	while IFS= read -r flags; do
		echo "\$ lscpu $flags"
		# The flags are words without quotes.
		LC_ALL=C.UTF-8 lscpu -s "$work/$name" $flags 2>&1 || echo "status $?"
	done < cases.txt > "golden/$name.txt"
done
