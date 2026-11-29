# Indexed and associative arrays.
declare -a list
declare -A count
for (( i = 0; i < 20000; i++ )); do
	list+=("v$(( i % 97 ))")
done
total=0
for v in "${list[@]}"; do
	(( count[$v]++ ))
done
for k in "${!count[@]}"; do
	(( total += count[$k] ))
done
for (( i = 0; i < ${#list[@]}; i += 2 )); do
	unset 'list[i]'
done
list=("${list[@]}")
echo "${#list[@]} ${#count[@]} $total ${count[v5]} ${list[0]} ${list[-1]}"
