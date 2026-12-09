# A script that summarizes a web server log with grep, sort, uniq, cut, tr,
# wc and head, without awk or sed.
seed=7
next() { (( seed = (seed * 1103515245 + 12345) % 2147483648 )); r=$(( seed >> 8 )); }
ips=(10.0.0.1 10.0.0.2 10.0.0.7 192.168.1.20 192.168.1.33 172.16.4.4 203.0.113.9 198.51.100.77)
paths=(/ /index.html /about /login /logout /api/v1/items /api/v1/items/42 /static/app.js /static/style.css /favicon.ico /admin)
codes=(200 200 200 200 304 301 404 500 403 200)
agents=("curl/8.0" "Mozilla/5.0 (X11; Linux x86_64)" "Googlebot/2.1" "python-requests/2.31")
methods=(GET GET GET POST HEAD)
{
	for (( i = 0; i < 3000; i++ )); do
		next; ip=${ips[r % ${#ips[@]}]}
		next; path=${paths[r % ${#paths[@]}]}
		next; code=${codes[r % ${#codes[@]}]}
		next; agent=${agents[r % ${#agents[@]}]}
		next; method=${methods[r % ${#methods[@]}]}
		next; size=$(( r % 50000 ))
		printf '%s - - [09/Dec/2026:%02d:%02d:%02d +0000] "%s %s HTTP/1.1" %s %d "-" "%s"\n' \
			"$ip" $(( i / 3600 % 24 )) $(( i / 60 % 60 )) $(( i % 60 )) "$method" "$path" "$code" "$size" "$agent"
	done
} > access.log
echo "requests: $(wc -l < access.log)"
echo "== top clients"
cut -d' ' -f1 access.log | sort | uniq -c | sort -k1,1nr -k2 | head -5
echo "== status codes"
cut -d'"' -f3 access.log | cut -d' ' -f2 | sort | uniq -c | sort -k2n
echo "== errors by path"
grep -E '" (4|5)[0-9][0-9] ' access.log | cut -d'"' -f2 | cut -d' ' -f2 | sort | uniq -c | sort -k1,1nr -k2 | head -5
echo "== methods"
cut -d'"' -f2 access.log | cut -d' ' -f1 | sort | uniq -c
echo "== agents"
cut -d'"' -f6 access.log | tr -s ' ' | tr '[:upper:]' '[:lower:]' | sort | uniq -c | sort -rn | head -3
echo "== api calls per hour"
grep -F '/api/' access.log | cut -d: -f2 | sort | uniq -c | head -3
echo "== bytes of 200s"
total=0
while read -r n; do (( total += n )); done < <(grep -F '" 200 ' access.log | cut -d' ' -f10)
echo "$total"
echo "== admin hits"
grep -c '/admin' access.log
grep -v -c 'Googlebot' access.log
grep -n '/logout' access.log | head -3 | cut -d: -f1 | tr '\n' ' '
echo
