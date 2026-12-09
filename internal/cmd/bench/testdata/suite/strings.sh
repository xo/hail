# A script that works on strings in bash alone: parameter expansion, case
# changes, substrings, replacement, printf -v and here-strings.
names=("alpha beta" "Gamma-Delta" "epsilon_zeta" "ETA theta iota" "kappa.lambda.mu")
slug() {
	local s=${1,,}
	s=${s//[^a-z0-9]/-}
	while [[ $s == *--* ]]; do s=${s//--/-}; done
	s=${s#-}
	printf '%s' "${s%-}"
}
for n in "${names[@]}"; do
	printf '%-18s slug=%-18s upper=%-18s len=%2d first=%s\n' "$n" "$(slug "$n")" "${n^^}" "${#n}" "${n:0:3}"
done
path=/usr/local/share/doc/app/README.md
echo "dir=${path%/*} base=${path##*/} ext=${path##*.} stem=${path%.*} top=${path#/*/}"
camel() {
	local out= part
	IFS='_-. ' read -r -a parts <<< "$1"
	for part in "${parts[@]}"; do out+=${part^}; done
	printf '%s\n' "$out"
}
for n in "${names[@]}"; do camel "$n"; done
text="the rain in spain stays mainly in the plain"
echo "${text//ain/AIN}"
echo "${text/#the/THE} | ${text/%plain/PLAIN}"
count=0
rest=$text
while [[ $rest == *ain* ]]; do rest=${rest#*ain}; (( count++ )); done
echo "ain appears $count times"
rev=
for (( i = ${#text} - 1; i >= 0; i-- )); do rev+=${text:i:1}; done
echo "$rev"
printf -v padded '%08.3f|%-6s|%x|%o|%e' 3.14159 ab 255 8 12345.678
echo "$padded"
words=()
for w in $text; do words+=("$w"); done
IFS=,; echo "${words[*]}"; unset IFS
echo "${words[@]:2:3}"
s=
for (( i = 0; i < 2000; i++ )); do s+="${i: -1}"; done
echo "${#s} ${s:100:20}"
k=0
for (( i = 0; i < 15000; i++ )); do
	v="item-$i-${i: -1}"
	[[ $v == item-*-[37] ]] && (( k++ ))
	v=${v^^}
	v=${v//-/_}
done
echo "matched $k last $v"
