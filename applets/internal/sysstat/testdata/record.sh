#!/bin/sh
# record.sh writes the answers of iostat and mpstat of sysstat 12.8.0 to the
# cases in cases.txt, for the system of samples.tree, into golden.txt:
#
#   PATH=FOLDER:$PATH sh applets/internal/sysstat/testdata/record.sh
#
# contrib/build-references.sh builds the programs into FOLDER. canned.c puts
# the files of samples.tree in place of those of the system. It needs a C
# compiler, and x86-64 for the first line of an answer.
#
# Two arguments in place of the defaults name another list of cases and
# another output.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
cases=${1:-$here/cases.txt} golden=${2:-$here/golden.txt}
for p in iostat mpstat; do
	case $($p -V 2>&1) in
	"sysstat version 12.8.0"*) ;;
	*)
		echo "record.sh: $p is not that of sysstat 12.8.0" >&2
		exit 1
		;;
	esac
done
work=$(mktemp -d /var/tmp/sysstat-golden.XXXXXX)
trap 'rm -rf "$work"' EXIT
cc -shared -fPIC -O1 -o "$work/canned.so" "$here/canned.c" -ldl
awk -v root="$work/tree" -f "$here/unpack.awk" "${TREE:-$here/samples.tree}"
# Each disk needs a node with its numbers in /dev, and a link in
# /sys/dev/block. canned.c reads the numbers from a file.
while read -r major minor name _; do
	echo "$major:$minor" > "$work/tree/all/dev/$name"
	for n in 0 1 2 3; do
		mkdir -p "$work/tree/$n/sys/dev/block"
		dir=$(cd "$work/tree/$n/sys/block" && find . -name "$name" -type d)
		ln -s "../../block/$dir" "$work/tree/$n/sys/dev/block/$major:$minor"
	done
done < "$work/tree/0/proc/diskstats"
while IFS= read -r line; do
	# A line holds variables, the program and its flags, without quotes.
	echo "\$ $line"
	status=0
	env -u S_COLORS -u S_COLORS_SGR -u S_TIME_FORMAT LC_ALL=C TZ=UTC CANNED="$work/tree" LD_PRELOAD="$work/canned.so" \
		timeout 10 env $line > "$work/answer" 2>&1 || status=$?
	# The help of the reference is under the GPL (D53).
	case $(head -n 1 "$work/answer") in
	Usage:*) echo "a usage error" ;;
	*) cat "$work/answer" ;;
	esac
	[ "$status" = 0 ] || echo "status $status"
done < "$cases" > "$golden"
