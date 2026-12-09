# A script that computes with numbers: shell arithmetic, seq, expr,
# factor, numfmt and sort -n, as a report of sizes or a check of ids does.
sum=0
for i in $(seq 1 500); do (( sum += i * i )); done
echo "sum of squares $sum"
seq -w 8 12 | tr '\n' ' '; echo
seq 0 0.25 1 | tr '\n' ' '; echo
seq 10 -3 1 | paste -s -d+ | tr -d '\n'; echo
factor 360 97 1001 65536 600851475143
expr 7 \* 6 + 1
expr 100 / 7 % 5
expr substr hello 2 3
numfmt --to=iec 1023 1024 1048576 123456789
numfmt --to=si 1500 2000000
numfmt --from=iec 4K 1M
printf '%d %x %o %X %#x\n' 255 255 255 3054 48879
printf '%.2f %5.1f %e\n' 3.14159 2.5 1234.5
echo $(( 2 ** 40 )) $(( -17 / 5 )) $(( -17 % 5 )) $(( 0x1f + 010 + 2#101 )) $(( 1 << 10 | 3 ))
for n in 12 7 300 45 9 1000 3 81; do echo "$n"; done | sort -n | tr '\n' ' '; echo
for n in 1K 3M 512 2G 10K; do echo "$n"; done | sort -h | tr '\n' ' '; echo
primes=()
for (( n = 2; ${#primes[@]} < 200; n++ )); do
	p=1
	for q in "${primes[@]}"; do (( q * q > n )) && break; (( n % q == 0 )) && { p=0; break; }; done
	(( p )) && primes+=("$n")
done
echo "200th prime ${primes[-1]}"
gcd() { local a=$1 b=$2 t; while (( b )); do t=$(( a % b )); a=$b; b=$t; done; echo "$a"; }
echo "gcd $(gcd 1071 462) $(gcd 270 192)"
x=1; for (( i = 0; i < 62; i++ )); do (( x *= 2 )); done; echo "$x $(( x * 2 )) $(( x * 4 ))"
