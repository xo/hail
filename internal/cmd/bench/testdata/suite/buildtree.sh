# A script in the style of a build: walk a tree of sources with find and
# xargs, count lines, copy the outputs to a build folder and list them.
for d in core net ui util test; do
	mkdir -p "src/$d" "include/$d"
	for (( i = 0; i < 40; i++ )); do
		{
			echo "#include \"$d/h$(( i % 5 )).h\""
			for (( j = 0; j <= i % 9; j++ )); do
				echo "int ${d}_f${i}_$j(int x) { return x + $j; }"
			done
		} > "src/$d/m$i.c"
	done
	for (( i = 0; i < 5; i++ )); do
		echo "#define ${d^^}_H$i $i" > "include/$d/h$i.h"
	done
	echo "notes for $d" > "src/$d/README"
done
echo "== sources"
find src -name '*.c' | wc -l
find src include -type f | sort | head -5
echo "== lines per folder"
for d in src/*/; do
	printf '%s %s\n' "${d%/}" "$(find "$d" -name '*.c' -print0 | xargs -0 cat | wc -l)"
done
echo "== largest files"
find src -name '*.c' -print0 | xargs -0 wc -l | sort -k1,1nr -k2 | head -4
echo "== files with 9 functions"
find src -name '*.c' | xargs grep -l '_8(int' | sort | tr '\n' ' '
echo
echo "== build"
mkdir -p build/obj
find src -name '*.c' | sort | while read -r f; do
	o=build/obj/$(basename "$f" .c)-$(basename "$(dirname "$f")").o
	cp "$f" "$o"
done
ls build/obj | wc -l
find build -type f -name '*-net.o' | sort | xargs -n 10 echo > batches
head -2 batches
find src -name README -exec cat {} + | sort
echo "== clean"
find build -name '*.o' -print0 | xargs -0 rm -f
find build -type f | wc -l
rmdir build/obj build && echo removed
