# A script that records and checks the sums of a set of files, as a
# release or a mirror does.
mkdir -p dist
for (( i = 0; i < 150; i++ )); do
	printf 'payload %d\n' "$i" > "dist/part$i.bin"
	for (( j = 0; j < i * 3; j++ )); do printf '%d:%d\n' "$i" "$j"; done >> "dist/part$i.bin"
done
(cd dist && sha256sum part*.bin) > SHA256SUMS
(cd dist && md5sum part*.bin) > MD5SUMS
wc -l SHA256SUMS MD5SUMS
head -2 SHA256SUMS
(cd dist && sha256sum -c ../SHA256SUMS) | tail -2
(cd dist && sha256sum --quiet -c ../SHA256SUMS) && echo "all good"
echo "tampered" >> dist/part17.bin
(cd dist && sha256sum -c ../SHA256SUMS 2>&1) | grep -v ': OK$'
echo "check status ${PIPESTATUS[0]}"
cksum dist/part1.bin dist/part2.bin
sha1sum dist/part5.bin
sha512sum dist/part6.bin | cut -c1-32
b2sum dist/part7.bin | cut -c1-32
cat dist/*.bin | md5sum
sum dist/part9.bin
base64 dist/part3.bin | head -2
base64 dist/part3.bin | base64 -d | cmp - dist/part3.bin && echo "base64 ok"
