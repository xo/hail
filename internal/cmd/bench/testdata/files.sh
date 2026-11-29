# Here-documents, redirections and a while read loop over a file.
for (( i = 0; i < 20000; i++ )); do
	echo "line $i $(( i % 13 ))"
done > data.txt
sum=0 lines=0
while read -r word n m; do
	(( sum += m, lines++ ))
done < data.txt
for (( i = 0; i < 300; i++ )); do
	cat <<EOF2 >> doc.txt
entry $i
	sum=$sum
EOF2
done
exec 3< doc.txt
read -r head <&3
exec 3<&-
echo "$lines $sum $head $(wc -l < doc.txt)"
