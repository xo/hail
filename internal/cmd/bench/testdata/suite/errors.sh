# A script that handles errors as careful scripts do: set -e, traps on
# EXIT and ERR, pipefail, subshells and the statuses of commands.
trap 'echo "exit trap, status $?"' EXIT
cleanup() { echo "cleanup $1"; }
step() { echo "step $1"; return "${2:-0}"; }
( set -e; step 1; step 2 3; step 3 ) ; echo "subshell status $?"
( set -e; step 1 || true; false && true; step 4 ); echo "and-or status $?"
( set -e; if step 5 1; then echo then; else echo else; fi; step 6 ) ; echo "if status $?"
( set -o pipefail; false | true; echo "pipefail status $?" )
( false | true; echo "no pipefail status $?" )
( trap 'echo "err trap at $LINENO"' ERR; step 7 9; echo after )
( set -eu; x=${unset_var:-default}; echo "x=$x"; : "${also_unset:?message here}"; echo not reached ) 2>&1 | grep -c 'message here'
f() { local rc; step 8 4; rc=$?; echo "f saw $rc"; return $(( rc + 1 )); }
f; echo "f returned $?"
ls no-such-file 2>&1
echo "ls status $?"
cat no-such-file
echo "cat status $?"
grep -q pattern /dev/null || echo "grep found nothing: $?"
mkdir d && mkdir d 2>/dev/null || echo "mkdir again failed"
rmdir d
for code in 0 1 2 126 127; do (exit $code); echo -n "$? "; done; echo
command -v no-such-command-here || echo "not found $?"
( trap 'cleanup INT' INT; kill -INT $BASHPID; echo "after kill" )
( trap 'cleanup TERM; exit 3' TERM; kill -TERM $BASHPID; echo not reached ); echo "trap exit $?"
false
