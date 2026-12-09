# A script that runs work in parallel, as a script of a build or a test
# runner does: background jobs, wait, process substitution, a coprocess
# and xargs -P.
mkdir -p results
work() {
	local n=$1 i sum=0
	for (( i = 0; i < n * 200; i++ )); do (( sum += i % 7 )); done
	echo "$n $sum" > "results/job$n"
}
pids=()
for n in 1 2 3 4 5 6 7 8; do
	work "$n" &
	pids+=($!)
done
fails=0
for p in "${pids[@]}"; do wait "$p" || (( fails++ )); done
echo "jobs done, $fails failed"
cat results/job* | sort -n | tr '\n' ' '; echo
( exit 3 ) &
wait $!
echo "status of the job $?"
sleep 0.01 &
sleep 0.2 &
wait -n
echo "one job ended"
wait
echo "all jobs ended"
while read -r line; do echo "got $line"; done < <(printf '%s\n' alpha beta gamma)
diff <(seq 1 5) <(seq 1 6) | head -3
paste <(seq 3) <(printf '%s\n' a b c)
coproc UPPER { tr a-z A-Z; }
# The shell unsets UPPER_PID when the coprocess ends, so keep it.
upper_pid=$UPPER_PID
echo "hello coprocess" >&"${UPPER[1]}"
exec {UPPER[1]}>&-
read -r reply <&"${UPPER[0]}"
wait "$upper_pid"
echo "$reply"
seq 1 40 | xargs -P 4 -n 5 echo | sort -n | head -3
results=$(for d in a b c; do (echo "$d$d") & done; wait)
echo "$results" | sort | tr '\n' ' '; echo
