# String operations and the forms of parameter expansion.
path=/usr/local/share/doc/hail/README.md
out= n=0
for (( i = 0; i < 20000; i++ )); do
	base=${path##*/}
	dir=${path%/*}
	ext=${base##*.}
	stem=${base%.*}
	up=${stem^^}
	low=${up,,}
	sub=${path:5:5}
	rep=${path//\//:}
	len=${#rep}
	word="item-$i"
	pad=${word/item/elem}
	(( n += len + ${#pad} ))
	if (( i % 1000 == 0 )); then
		out+="$dir|$ext|$low|$sub|${rep:0:12}|$pad "
	fi
done
echo "$n"
echo "${out% }"
