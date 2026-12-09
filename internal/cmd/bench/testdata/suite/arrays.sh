# A script that keeps records in arrays: an inventory with associative
# arrays, totals by group, mapfile and read -a.
cat > inventory.txt <<'DATA'
sku,name,group,qty,price
A100,bolt M4,hardware,250,0.12
A101,bolt M5,hardware,120,0.15
A102,nut M4,hardware,400,0.05
B200,cable 1m,electrical,35,2.50
B201,cable 2m,electrical,20,3.75
B202,plug,electrical,60,1.10
C300,glue,supplies,12,4.99
C301,tape,supplies,48,1.99
C302,gloves,supplies,30,0.89
D400,drill bit 6mm,tools,15,3.20
D401,drill bit 8mm,tools,9,3.80
D402,saw blade,tools,4,12.50
DATA
mapfile -t lines < inventory.txt
echo "records: $(( ${#lines[@]} - 1 ))"
declare -A qty_by_group value_by_group count_by_group
declare -a groups=()
for line in "${lines[@]:1}"; do
	IFS=, read -r sku name group qty price <<< "$line"
	cents=$(( 10#${price%.*} * 100 + 10#${price#*.} ))
	if [[ -z ${count_by_group[$group]+set} ]]; then groups+=("$group"); fi
	(( qty_by_group[$group] += qty ))
	(( value_by_group[$group] += qty * cents ))
	(( count_by_group[$group]++ ))
	(( qty < 20 )) && low+=("$sku")
done
for g in "${groups[@]}"; do
	v=${value_by_group[$g]}
	printf '%-11s items=%d qty=%4d value=%d.%02d\n' "$g" "${count_by_group[$g]}" "${qty_by_group[$g]}" $(( v / 100 )) $(( v % 100 ))
done
echo "low stock: ${low[*]}"
echo "groups sorted: $(printf '%s\n' "${!qty_by_group[@]}" | sort | tr '\n' ' ')"
declare -A seen
dups=0
for (( i = 0; i < 20000; i++ )); do
	key=$(( (i * 7919) % 1543 ))
	if [[ -n ${seen[$key]} ]]; then (( dups++ )); else seen[$key]=$i; fi
done
echo "distinct ${#seen[@]} duplicates $dups"
stack=()
for tok in 3 4 + 2 '*' 7 - 10 5 / +; do
	case $tok in
	[0-9]*) stack+=("$tok") ;;
	*)
		b=${stack[-1]}; unset 'stack[-1]'
		a=${stack[-1]}; unset 'stack[-1]'
		stack+=($(( a $tok b )))
		;;
	esac
done
echo "rpn: ${stack[*]}"
read -r -a parts <<< "one two three four five"
parts=("${parts[@]/#/<}")
parts=("${parts[@]/%/>}")
echo "${parts[*]} ${#parts[@]} ${!parts[*]}"
matrix=()
for (( r = 0; r < 30; r++ )); do for (( c = 0; c < 30; c++ )); do matrix[r * 30 + c]=$(( r * c % 17 )); done; done
sum=0
for v in "${matrix[@]}"; do (( sum += v )); done
echo "matrix sum $sum"
