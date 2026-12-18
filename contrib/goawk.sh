#!/bin/bash
# goawk.sh follows GoAWK for the copy of it in applets/awk/internal/goawk
# (D60). The copy follows the commit of GoAWK in upstream.txt, and hail
# changes the copy where its rules need it. Each change of hail in the copy
# has a comment that starts with "hail:".
#
#   contrib/goawk.sh check
#   contrib/goawk.sh update [REF]
#
# check lists the commits of GoAWK after the pinned commit that change a file
# of the copy. update applies the changes of GoAWK from the pinned commit to
# REF to the copy, and pins REF. REF is the master branch of GoAWK by
# default. A hunk that does not apply goes to a file with the suffix .rej
# beside its file. Merge each one by hand, and then delete it.
#
# The clone of GoAWK is in /var/tmp/hail-goawk, or in HAIL_GOAWK_DIR.
set -euo pipefail

url=https://github.com/benhoyt/goawk.git
clone=${HAIL_GOAWK_DIR:-/var/tmp/hail-goawk}
root=$(git rev-parse --show-toplevel)
copy=applets/awk/internal/goawk
# the folders and files of GoAWK that the copy holds
paths=(interp parser lexer internal/ast internal/compiler internal/resolver internal/parseutil LICENSE.txt)

usage() {
	echo "usage: goawk.sh check | update [REF]" >&2
	exit 2
}

[ $# -ge 1 ] || usage
pin=$(cat "$root/$copy/upstream.txt")

if [ -d "$clone" ]; then
	git -C "$clone" fetch --quiet --tags origin
else
	git clone --quiet --bare "$url" "$clone"
	git -C "$clone" config remote.origin.fetch '+refs/heads/*:refs/remotes/origin/*'
	git -C "$clone" fetch --quiet --tags origin
fi

case $1 in
check)
	[ $# -eq 1 ] || usage
	log=$(git -C "$clone" log --oneline "$pin..origin/master" -- "${paths[@]}")
	if [ -z "$log" ]; then
		echo "The copy is at $pin. GoAWK has no later commit that changes the copy."
	else
		echo "The copy is at $pin. These later commits of GoAWK change the copy:"
		echo "$log"
	fi
	;;
update)
	[ $# -le 2 ] || usage
	ref=$(git -C "$clone" rev-parse --verify "${2:-origin/master}^{commit}")
	if [ "$ref" = "$pin" ]; then
		echo "The copy is at $pin already."
		exit 0
	fi
	# The copy imports its packages under the path of hail.
	git -C "$clone" diff --binary "$pin" "$ref" -- "${paths[@]}" |
		sed 's#github\.com/benhoyt/goawk/#github.com/xo/hail/applets/awk/internal/goawk/#g' > "$root/$copy/update.patch"
	status=0
	(cd "$root" && git apply --reject --directory="$copy" "$copy/update.patch") || status=$?
	echo "$ref" > "$root/$copy/upstream.txt"
	echo "The copy is at $ref. The patch is in $copy/update.patch. Delete it when the update is done."
	if [ $status -ne 0 ]; then
		echo "Some hunks did not apply. Merge each file $copy/**/*.rej by hand." >&2
		exit 1
	fi
	;;
*)
	usage
	;;
esac
