# A script that packs a release: make a tree, list it with find, pack it
# with tar, compress it with gzip, and unpack it in another folder.
mkdir -p app-1.0/bin app-1.0/lib app-1.0/share/doc
for f in app helper; do printf '#!/bin/sh\necho %s\n' "$f" > "app-1.0/bin/$f"; done
chmod 755 app-1.0/bin/*
for (( i = 0; i < 30; i++ )); do
	printf 'library %d\n' "$i" > "app-1.0/lib/lib$i.so"
	for (( j = 0; j < i; j++ )); do echo "symbol_$j"; done >> "app-1.0/lib/lib$i.so"
done
printf 'README for app\n%.0s' {1..50} > app-1.0/share/doc/README
find app-1.0 | sort > manifest
wc -l < manifest
tar -cf app-1.0.tar --no-recursion -T manifest
tar -tf app-1.0.tar | sort | head -5
tar -tf app-1.0.tar | wc -l
gzip -n -9 -c app-1.0.tar > app-1.0.tar.gz
gzip -t app-1.0.tar.gz && echo "gzip test ok"
gunzip -c app-1.0.tar.gz | cmp - app-1.0.tar && echo "round trip ok"
mkdir out
tar -xzf app-1.0.tar.gz -C out
(cd out && find . -type f | sort | xargs md5sum) > sums.out
(find app-1.0 -type f | sort | xargs md5sum | while read -r s f; do echo "$s  ./$f"; done) > sums.in
diff sums.in sums.out && echo "trees match"
[ -x out/app-1.0/bin/app ] && echo "mode kept"
tar -xOf app-1.0.tar app-1.0/lib/lib3.so
zcat app-1.0.tar.gz | tar -tf - app-1.0/share/doc/README
