# A short run of a test library in the style of the one of git: each test
# is a string that eval runs in a subshell, and test_cmp compares files
# with diff.
test_count=0 test_success=0 test_failure=0
say() { printf '%s\n' "$*"; }
test_expect_success() {
	local desc=$1 body=$2
	(( test_count++ ))
	if ( eval "$body" ) > "out.$test_count" 2> "err.$test_count"; then
		(( test_success++ ))
		say "ok $test_count - $desc"
	else
		(( test_failure++ ))
		say "not ok $test_count - $desc"
		sed_free=$(head -3 "err.$test_count")
		[ -n "$sed_free" ] && printf '#\t%s\n' "$sed_free"
	fi
}
test_expect_failure() {
	local desc=$1 body=$2
	(( test_count++ ))
	if ( eval "$body" ) > /dev/null 2>&1; then
		say "ok $test_count - $desc # TODO known breakage vanished"
	else
		say "not ok $test_count - $desc # TODO known breakage"
	fi
}
test_cmp() { diff -u --label expect --label actual "$1" "$2"; }
test_line_count() {
	local n
	n=$(wc -l < "$3")
	test "$n" "$1" "$2" || { echo "test_line_count: $3 has $n lines" >&2; return 1; }
}
test_must_fail() { if "$@"; then echo "test_must_fail: $1 succeeded" >&2; return 1; fi; return 0; }

test_expect_success 'setup' '
	mkdir -p repo/sub &&
	printf "%s\n" one two three > repo/file &&
	cp repo/file repo/sub/copy &&
	echo content > repo/sub/other
'
test_expect_success 'files are equal' 'test_cmp repo/file repo/sub/copy'
test_expect_success 'line count' 'test_line_count = 3 repo/file'
test_expect_success 'sorted listing' '
	(cd repo && find . -type f | sort) > actual &&
	printf "%s\n" ./file ./sub/copy ./sub/other > expect &&
	test_cmp expect actual
'
test_expect_success 'a change is seen' '
	echo four >> repo/sub/copy &&
	test_must_fail test_cmp repo/file repo/sub/copy
'
test_expect_success 'diff output' '
	test_must_fail diff -u --label a --label b repo/file repo/sub/copy > d.out &&
	grep -c "^+four" d.out
'
test_expect_success 'this test fails' '
	echo expected-failure >&2 &&
	test_line_count = 5 repo/file
'
test_expect_failure 'an old bug' 'false'
for (( i = 1; i <= 60; i++ )); do
	test_expect_success "loop $i" "
		x=\$(( $i * $i )) &&
		echo \$x > sq.$i &&
		test \"\$(cat sq.$i)\" = $(( i * i ))
	"
done
test_expect_success 'cleanup' 'rm -rf repo && ! test -d repo'
printf '# passed %d of %d, %d failed\n' "$test_success" "$test_count" "$test_failure"
cat err.7
(( test_failure == 1 ))
echo "status $?"
