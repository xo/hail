# A script in the style of a build: make a tree of sources, find the
# headers that each one includes, decide what to rebuild, and write rules.
mkdir -p src include obj
for (( i = 0; i < 400; i++ )); do
	{
		echo "#include \"h$(( i % 7 )).h\""
		echo "#include \"h$(( (i * 3) % 7 )).h\""
		echo "int f$i(void) { return $i; }"
	} > "src/m$i.c"
done
for (( i = 0; i < 7; i++ )); do
	echo "#define H$i $i" > "include/h$i.h"
done
declare -A deps
rules=0 rebuild=0
for src in src/*.c; do
	name=${src##*/}
	obj=obj/${name%.c}.o
	list=
	while IFS= read -r line; do
		if [[ $line =~ ^#include\ \"([^\"]+)\" ]]; then
			list+=" include/${BASH_REMATCH[1]}"
		fi
	done < "$src"
	deps[$obj]=${list# }
	if [[ ! -e $obj || $src -nt $obj ]]; then
		(( rebuild++ ))
		: > "$obj"
	fi
	printf '%s: %s %s\n\tcc -c -o $@ $<\n' "$obj" "$src" "${deps[$obj]}" >> Makefile
	(( rules++ ))
done
objs=$(printf '%s\n' "${!deps[@]}" | sort | tr '\n' ' ')
echo "all: ${objs% }" >> Makefile
echo "$rules rules, $rebuild to build, $(grep -c 'cc -c' Makefile) commands, ${#objs} bytes"
