#!/bin/bash
# applet-suites.sh runs the test suites of GNU coreutils, BusyBox, toybox and
# icdiff
# with links to hail first on PATH, and with the programs of the host, and
# compares the two (D51, W87):
#
#   go run ./internal/cmd/appletgolden -build hail -dir /var/tmp/hail-applets
#   contrib/fetch-applet-sources.sh
#   contrib/applet-suites.sh /var/tmp/hail-applets
#
# The first argument is a folder that holds a link to hail for each applet,
# as appletgolden -build hail makes it. The second is the folder of the
# sources that fetch-applet-sources.sh fetched, /var/tmp/hail-suites by
# default. The third is the folder of the work, /var/tmp/hail-applet-suites
# by default. The script copies each suite there, so that the fetched
# sources stay as they were. It builds coreutils there the first time, which
# needs a C compiler and takes a few minutes, and makes the default
# configuration of BusyBox, which the tests of BusyBox read.
#
# Each suite runs twice. The run "hail" puts the links first on PATH, so
# that every command of a test that hail has is an applet. In coreutils it
# puts the links in place of the programs in src, which the tests put first
# on PATH. The run "host" uses the programs of the host, or the programs
# that coreutils built. Many tests of BusyBox and toybox test options that
# only BusyBox or toybox has, so the run "host" tells which tests can pass.
#
# HAIL_SUITES names the suites to run, "coreutils busybox toybox" by
# default. The suite icdiff runs only when HAIL_SUITES names it.
# HAIL_SUITE_APPLETS names the applets whose tests run, all the applets of
# the folder of links by default.
#
# The results are in WORK/results: a file NAME-RUN.tsv for each suite and
# run, with the applet, the test and its result on each line, and
# summary.txt, with the counts by applet and the tests that pass on the
# host and not under hail. The suites are under the GPL, except toybox,
# and the repository never holds a file of them (rule 6 of AGENTS.md).
set -euo pipefail

# Every run of hail happens inside limits of processes and memory (rule 15
# of AGENTS.md).
if [ -z "${HAIL_CONTAINED:-}" ]; then
	exec "$(dirname "$0")/contain.sh" "$0" "$@"
fi

[ $# -ge 1 ] || {
	echo "usage: applet-suites.sh LINKS [SUITES] [WORK]" >&2
	exit 2
}
links=$(realpath "$1")
suites=$(realpath "${2:-/var/tmp/hail-suites}")
work=${3:-/var/tmp/hail-applet-suites}
mkdir -p "$work/results"
work=$(realpath "$work")
results=$work/results

coreutils=coreutils-9.12
busybox=busybox-1.38.0
toybox=toybox-0.8.15
icdiff=icdiff-release-2.0.10

[ -x "$links/hail" ] || {
	echo "applet-suites.sh: $links holds no hail" >&2
	exit 1
}

# The applets: each link of the folder, or HAIL_SUITE_APPLETS.
if [ -n "${HAIL_SUITE_APPLETS:-}" ]; then
	applets=$HAIL_SUITE_APPLETS
else
	applets=$(find "$links" -maxdepth 1 -type l -printf '%f\n' | grep -v '^\[$' | sort | tr '\n' ' ')
fi

# A test that runs longer than this is killed, and counts as a failure.
# The timeout of the host does it, because the timeout that PATH finds
# first in a run of hail is the applet.
limit=600
timeout=$(type -P timeout)
setsid=$(type -P setsid)
pkill=$(type -P pkill)

# insession runs a command in a session of its own, and then kills what is
# left in the session. A test can leave a program that runs in the
# background, as the test of killall of toybox does when killall fails.
# Such a program holds the pipe of the output open, and the run never
# ends. The function names each program by its path, because the caller
# can put the links first on PATH.
insession() {
	local sid=$work/session.pid
	"$setsid" -w /bin/sh -c 'echo $$ > "$0"; exec "$@"' "$sid" "$@" || true
	"$pkill" -KILL -s "$(< "$sid")" 2> /dev/null || true
}

# copy NAME copies the suite NAME into the work folder once.
copy() {
	if [ ! -d "$work/$1" ]; then
		[ -d "$suites/$1" ] || {
			echo "applet-suites.sh: no $suites/$1: run contrib/fetch-applet-sources.sh" >&2
			exit 1
		}
		cp -a "$suites/$1" "$work/$1"
	fi
}

# hostlinks makes a folder with a link to the program of the host for each
# applet that the host has, and prints its path.
hostlinks() {
	local dir=$work/host-links name p
	mkdir -p "$dir"
	for name in $applets; do
		p=$(PATH=/usr/local/bin:/usr/bin:/bin type -P "$name" || true)
		case $p in
		/*) ln -sfn "$p" "$dir/$name" ;;
		esac
	done
	echo "$dir"
}

# toybox runs the tests of toybox for each applet, with the links of the
# folder $1 first on PATH. TEST_HOST makes the tests run the command that
# PATH finds instead of a build of toybox. It writes the results to $2.
run_toybox() {
	local dir=$1 out=$2 name line
	copy "$toybox"
	: > "$out"
	for name in $applets; do
		[ -f "$work/$toybox/tests/$name.test" ] || continue
		[ -e "$dir/$name" ] || continue
		(cd "$work/$toybox" && PATH=$dir:$PATH TEST_HOST=1 VERBOSE="all quiet" \
			insession "$timeout" -k 10 "$limit" bash scripts/test.sh "$name" < /dev/null 2>&1) |
			head -c 10000000 |
			while IFS= read -r line; do
				case $line in
				PASS:* | FAIL:* | SKIP:*)
					printf '%s\t%s\t%s\n' "$name" "${line#*: }" "${line%%:*}" >> "$out"
					;;
				esac
			done
	done
}

# busybox runs the tests of BusyBox for each applet. The tests run the
# command busybox, and runtest makes links to it. The command busybox here
# is a script that runs the program of the same name in the folder $1. It
# writes the results to $2.
run_busybox() {
	local dir=$1 out=$2 name line bin
	copy "$busybox"
	if [ ! -f "$work/$busybox/.config" ]; then
		(cd "$work/$busybox" && make defconfig > /dev/null 2>&1)
	fi
	bin=$work/busybox-bin
	rm -rf "$bin"
	mkdir -p "$bin"
	cp "$work/$busybox/.config" "$bin/.config"
	{
		echo '#!/bin/sh'
		echo "dir='$dir'"
		echo 'name=${0##*/}'
		echo 'if [ "$name" = busybox ]; then'
		echo '	if [ $# -eq 0 ]; then'
		echo '		echo "Currently defined functions:"'
		echo '		ls "$dir" | grep -v "^\[" | tr "\n" " " | sed "s/ /, /g"; echo'
		echo '		exit 0'
		echo '	fi'
		echo '	name=$1'
		echo '	shift'
		echo 'fi'
		echo 'exec "$dir/$name" "$@"'
	} > "$bin/busybox"
	chmod +x "$bin/busybox"
	: > "$out"
	for name in $applets; do
		[ -e "$dir/$name" ] || continue
		[ -f "$work/$busybox/testsuite/$name.tests" ] || [ -d "$work/$busybox/testsuite/$name" ] || continue
		(cd "$work/$busybox/testsuite" && PATH=$dir:$PATH bindir=$bin \
			insession "$timeout" -k 10 "$limit" ./runtest "$name" < /dev/null 2>&1) |
			head -c 10000000 |
			while IFS= read -r line; do
				case $line in
				PASS:* | FAIL:* | SKIPPED:* | UNTESTED:*)
					printf '%s\t%s\t%s\n' "$name" "${line#*: }" "${line%%:*}" >> "$out"
					;;
				esac
			done
	done
}

# run_icdiff runs the cases of test.sh of icdiff, the calls of check_gold,
# with the program icdiff of the folder $1 first on PATH. Each case
# compares the output and the status with a gold file of the release. The
# lines of test.sh between the first call of check_gold and the test of git
# run in a copy of the release, with a check_gold of this script. The test
# of git and the checks of the style of the source do not run. It writes
# the results to $2.
run_icdiff() {
	local dir=$1 out=$2
	copy "$icdiff"
	[ -e "$dir/icdiff" ] || {
		: > "$out"
		return
	}
	{
		echo 'check_gold() {'
		echo '	local expect=$1 gold=tests/$2 tmp=$work/icdiff.output status'
		echo '	shift 2'
		echo '	icdiff "$@" > "$tmp" 2>&1'
		echo '	status=$?'
		echo '	if cmp -s "$gold" "$tmp" && [ "$status" = "$expect" ]; then'
		echo '		printf "icdiff\t%s\tPASS\n" "$gold"'
		echo '	else'
		echo '		printf "icdiff\t%s\tFAIL\n" "$gold"'
		echo '	fi'
		echo '}'
		awk '/^check_gold /{on=1} /^if git show/{on=0} on' "$work/$icdiff/test.sh"
	} > "$work/icdiff-cases.sh"
	(cd "$work/$icdiff" && PATH=$dir:$PATH work=$work \
		insession "$timeout" -k 10 "$limit" bash "$work/icdiff-cases.sh" < /dev/null 2>&1) |
		head -c 10000000 | grep '^icdiff	' > "$out" || true
}

# icdifflinks makes a folder with a link to the program icdiff of the
# fetched release, the reference of the applet icdiff (W133), and prints its
# path.
icdifflinks() {
	local dir=$work/icdiff-links
	mkdir -p "$dir"
	ln -sfn "$suites/$icdiff/icdiff" "$dir/icdiff"
	echo "$dir"
}

# coreutils_tests prints the tests of coreutils of the applets: the tests
# in tests/NAME, and the tests in tests/misc whose name starts with NAME.
coreutils_tests() {
	local name t
	awk '/^all_tests =/,/^$/' "$work/$coreutils/tests/local.mk" | grep -o 'tests/[^ ]*\.\(sh\|pl\|xpl\)' |
		while read -r t; do
			for name in $applets; do
				case $t in
				tests/"$name"/* | tests/misc/"$name".* | tests/misc/"$name"-*)
					printf '%s\t%s\n' "$name" "$t"
					break
					;;
				esac
			done
		done
	# The tests of install are in tests/install, and the program is
	# ginstall.
}

# run_coreutils runs the tests of coreutils of the applets with make. With
# $1 set to hail, each program of src that hail has is a link to hail
# first. It writes the results to $2.
run_coreutils() {
	local mode=$1 out=$2 src name p list
	copy "$coreutils"
	src=$work/$coreutils/src
	if [ ! -x "$src/cat" ] && [ ! -e "$src/cat.gnu" ]; then
		(cd "$work/$coreutils" && ./configure --quiet --disable-nls > "$work/coreutils-build.log" 2>&1 &&
			make -j"$(nproc)" >> "$work/coreutils-build.log" 2>&1)
	fi
	# Put the programs of coreutils back, then put the links in their
	# place for the run of hail.
	for p in "$src"/*.gnu; do
		[ -e "$p" ] || continue
		mv -f "$p" "${p%.gnu}"
	done
	if [ "$mode" = hail ]; then
		for name in $applets; do
			p=$src/$name
			[ "$name" = install ] && p=$src/ginstall
			[ -f "$p" ] && [ -x "$p" ] || continue
			mv "$p" "$p.gnu"
			if [ "$name" = install ]; then
				# The program is named ginstall, and hail runs an
				# applet by the name of its link.
				printf '#!/bin/bash\nexec -a install %q "$@"\n' "$links/install" > "$p"
				chmod +x "$p"
			else
				ln -s "$links/$name" "$p"
			fi
		done
		[ -x "$src/[.gnu" ] || { mv "$src/[" "$src/[.gnu" && ln -s "$links/[" "$src/["; }
	fi
	coreutils_tests > "$work/coreutils-tests.tsv"
	list=$(cut -f2 "$work/coreutils-tests.tsv" | tr '\n' ' ')
	(cd "$work/$coreutils" && find tests -name '*.trs' -delete && find tests -name '*.log' -delete &&
		make -k -j"$(nproc)" check-TESTS TESTS="$list" SUBDIRS=. VERBOSE=no \
			SH_LOG_COMPILER="$timeout -k 10 $limit /bin/sh" \
			TESTSUITE_PERL="$timeout -k 10 $limit $(type -P perl)" < /dev/null > "$work/coreutils-$mode.log" 2>&1 || true)
	: > "$out"
	while IFS=$'\t' read -r name p; do
		local trs=$work/$coreutils/${p%.*}.trs res
		res=$(sed -n 's/^:test-result: //p' "$trs" 2> /dev/null | head -n 1)
		printf '%s\t%s\t%s\n' "$name" "$p" "${res:-ERROR}" >> "$out"
	done < "$work/coreutils-tests.tsv"
	# Put the programs of coreutils back.
	for p in "$src"/*.gnu; do
		[ -e "$p" ] || continue
		rm -f "${p%.gnu}"
		mv -f "$p" "${p%.gnu}"
	done
}

host=$(hostlinks)
for suite in ${HAIL_SUITES:-coreutils busybox toybox}; do
	echo "running the suite of $suite"
	case $suite in
	toybox)
		run_toybox "$links" "$results/toybox-hail.tsv"
		run_toybox "$host" "$results/toybox-host.tsv"
		;;
	busybox)
		run_busybox "$links" "$results/busybox-hail.tsv"
		run_busybox "$host" "$results/busybox-host.tsv"
		;;
	icdiff)
		run_icdiff "$links" "$results/icdiff-hail.tsv"
		run_icdiff "$(icdifflinks)" "$results/icdiff-host.tsv"
		;;
	coreutils)
		run_coreutils host "$results/coreutils-host.tsv"
		run_coreutils hail "$results/coreutils-hail.tsv"
		;;
	*)
		echo "applet-suites.sh: no suite $suite" >&2
		exit 1
		;;
	esac
done

# The summary: for each suite and applet, the tests that pass under hail and
# on the host, and the names of the tests that pass on the host and not
# under hail.
for suite in coreutils busybox toybox icdiff; do
	[ -f "$results/$suite-hail.tsv" ] && [ -f "$results/$suite-host.tsv" ] || continue
	awk -F '\t' -v suite="$suite" '
		FNR == NR { host[$1 "\t" $2] = $3; next }
		{
			apps[$1] = 1
			total[$1]++
			if ($3 == "PASS") hail[$1]++
			if (host[$1 "\t" $2] == "PASS") {
				hostpass[$1]++
				if ($3 != "PASS") lost[$1] = lost[$1] "\n    " $2 " (" $3 ")"
			}
		}
		END {
			n = asorti(apps, names)
			for (i = 1; i <= n; i++) {
				a = names[i]
				printf "%s %s: %d of %d pass under hail, %d on the host%s\n", suite, a, hail[a], total[a], hostpass[a], lost[a]
			}
		}' "$results/$suite-host.tsv" "$results/$suite-hail.tsv"
done > "$results/summary.txt"
echo "the results are in $results"
