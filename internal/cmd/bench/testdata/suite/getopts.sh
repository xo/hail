# A script that reads command lines as a tool does: getopts, long options
# by hand, shift, usage errors and exit statuses of functions.
usage() { echo "usage: tool [-v] [-n NUM] [-o FILE] [--color=WHEN] ARG..." >&2; return 2; }
tool() {
	local OPTIND=1 opt verbose=0 num=1 out=- color=auto
	local -a args=()
	while (( $# )); do
		case $1 in
		--color=*) color=${1#*=}; shift; continue ;;
		--color) color=$2; shift 2; continue ;;
		--) shift; args+=("$@"); break ;;
		--*) echo "tool: unknown option $1" >&2; usage; return ;;
		esac
		OPTIND=1
		while getopts ':vn:o:' opt; do
			case $opt in
			v) (( verbose++ )) ;;
			n) [[ $OPTARG =~ ^[0-9]+$ ]] || { echo "tool: bad number: $OPTARG" >&2; return 2; }; num=$OPTARG ;;
			o) out=$OPTARG ;;
			:) echo "tool: -$OPTARG needs a value" >&2; usage; return ;;
			\?) echo "tool: unknown option -$OPTARG" >&2; usage; return ;;
			esac
		done
		shift $(( OPTIND - 1 ))
		if (( $# )) && [[ $1 != -* ]]; then args+=("$1"); shift; fi
	done
	(( ${#args[@]} )) || { usage; return; }
	printf 'v=%d n=%d o=%s color=%s args=%s\n' "$verbose" "$num" "$out" "$color" "${args[*]}"
}
run() { tool "$@"; echo "  -> $?"; }
run -v a
run -vv -n 3 b c
run -n3 -oout.txt x
run --color=never -v y -- -z
run -x a
run -n
run -n abc z
run --bogus
run
run a -v b -n 9 c
run --color always d
for (( i = 0; i < 2000; i++ )); do
	tool -v -n $(( i % 50 )) -o "f$i" "arg$i" > /dev/null 2>&1 || echo "failed at $i"
done
echo "loop done"
set -- one "two words" three
echo "$# $2"
shift
echo "$# $*"
set -- "$@" four
for a; do printf '[%s]' "$a"; done
echo
