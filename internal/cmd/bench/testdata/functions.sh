# Function calls, local variables and recursion.
fib() {
	if (( $1 < 2 )); then
		r=$1
		return
	fi
	local a
	fib $(( $1 - 1 ))
	a=$r
	fib $(( $1 - 2 ))
	r=$(( a + r ))
}
fib 20
echo "fib $r"
add() {
	local -i x=$1 y=$2
	sum=$(( x + y ))
}
acc=0
for (( i = 0; i < 20000; i++ )); do
	add "$acc" "$i"
	acc=$sum
done
echo "acc $acc"
depth() {
	local n=$1
	if (( n > 0 )); then
		depth $(( n - 1 ))
	else
		echo "depth ${#FUNCNAME[@]}"
	fi
}
depth 500
