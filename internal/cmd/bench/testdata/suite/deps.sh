# A script that orders build targets by their dependencies, as make does,
# with recursive functions in bash and with tsort.
declare -A deps=(
	[app]="libnet libui libcore"
	[libnet]="libcore libssl"
	[libui]="libcore libgfx"
	[libgfx]="libcore libpng"
	[libpng]="libz"
	[libssl]="libcrypto"
	[libcrypto]="libcore"
	[libcore]="libc"
	[libz]="libc"
	[libc]=""
	[tests]="app libtest"
	[libtest]="libcore"
)
declare -A state
order=()
visit() {
	local t=$1 d
	case ${state[$t]} in
	done) return 0 ;;
	active) echo "cycle at $t" >&2; return 1 ;;
	esac
	state[$t]=active
	for d in ${deps[$t]}; do visit "$d" || return; done
	state[$t]=done
	order+=("$t")
}
visit tests
echo "build order: ${order[*]}"
depth() {
	local t=$1 d best=0 n
	for d in ${deps[$t]}; do
		n=$(depth "$d")
		(( n > best )) && best=$n
	done
	echo $(( best + 1 ))
}
for t in libc libz libpng libgfx app tests; do echo "$t depth $(depth "$t")"; done
for t in "${!deps[@]}"; do for d in ${deps[$t]}; do echo "$d $t"; done; done | sort | tsort | tr '\n' ' '
echo
deps[libc]=app
state=()
order=()
visit tests
echo "cycle status $?"
fib() { local n=$1; (( n < 2 )) && { echo "$n"; return; }; echo $(( $(fib $(( n - 1 ))) + $(fib $(( n - 2 ))) )); }
echo "fib $(fib 14)"
hanoi() { (( $1 == 0 )) && return; hanoi $(( $1 - 1 )) "$2" "$4" "$3"; (( moves++ )); hanoi $(( $1 - 1 )) "$4" "$3" "$2"; }
moves=0
hanoi 12 a c b
echo "hanoi moves $moves"
