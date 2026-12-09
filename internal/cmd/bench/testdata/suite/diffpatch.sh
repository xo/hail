# A script that compares two versions of a tree with diff and cmp, makes a
# patch, and applies it with patch.
mkdir -p old new
for (( i = 0; i < 40; i++ )); do
	for (( j = 0; j < 40; j++ )); do echo "file $i line $j"; done > "old/f$i.txt"
	cp "old/f$i.txt" "new/f$i.txt"
done
{
	for (( j = 0; j < 40; j++ )); do
		if (( j == 5 )); then echo "file 3 line 5 changed"
		elif (( j == 20 )); then echo "inserted line"; echo "file 3 line 20"
		elif (( j != 30 )); then echo "file 3 line $j"
		fi
	done
} > new/f3.txt
echo "added" >> new/f7.txt
echo "a new file" > new/f40.txt
cmp old/f1.txt new/f1.txt && echo "f1 same"
cmp old/f3.txt new/f3.txt
echo "cmp status $?"
diff -q old new
echo "diff -q status $?"
diff -u --label old/f3.txt --label new/f3.txt old/f3.txt new/f3.txt
diff old/f7.txt new/f7.txt
diff -c --label a --label b old/f7.txt new/f7.txt | head -8
for i in 3 7; do diff -u --label "old/f$i.txt" --label "new/f$i.txt" "old/f$i.txt" "new/f$i.txt"; done > change.patch
wc -l < change.patch
cp -r old work
(cd work && patch -p1 < ../change.patch)
diff -r -q work new
echo "after patch $?"
diff -u work/f3.txt new/f3.txt > /dev/null && echo "f3 patched"
