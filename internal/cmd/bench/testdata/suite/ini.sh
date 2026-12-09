# A script that reads a configuration file in the INI format with read and
# regular expressions, and prints it back in another form.
cat > app.ini <<'DATA'
; comment
[server]
host = 0.0.0.0
port=8080
  workers = 4   

[database]
url = postgres://app@db/app
pool = 10
timeout = 30s
# another comment
[logging]
level = info
file = /var/log/app.log
format = "%(time)s %(level)s %(msg)s"
[feature.flags]
new_ui = true
beta = false
DATA
declare -A conf
section=
lineno=0
while IFS= read -r line || [[ -n $line ]]; do
	(( lineno++ ))
	[[ $line =~ ^[[:space:]]*([#;]|$) ]] && continue
	if [[ $line =~ ^\[([^]]+)\]$ ]]; then
		section=${BASH_REMATCH[1]}
		continue
	fi
	if [[ $line =~ ^[[:space:]]*([A-Za-z_]+)[[:space:]]*=[[:space:]]*(.*[^[:space:]])[[:space:]]*$ ]]; then
		key=${BASH_REMATCH[1]} value=${BASH_REMATCH[2]}
		value=${value#\"}
		value=${value%\"}
		conf[$section.$key]=$value
	else
		echo "app.ini:$lineno: cannot read: $line" >&2
	fi
done < app.ini
for k in $(printf '%s\n' "${!conf[@]}" | sort); do
	printf '%s=%q\n' "${k^^}" "${conf[$k]}" | tr . _
done
get() { local v=${conf[$1]-}; printf '%s\n' "${v:-$2}"; }
echo "port $(get server.port 80) missing $(get server.missing none)"
t=$(get database.timeout 0)
case $t in *s) echo "timeout ${t%s} seconds" ;; *m) echo "timeout $(( ${t%m} * 60 )) seconds" ;; esac
[[ $(get feature.flags.new_ui false) == true ]] && echo "new ui on"
printf '%s\n' "${!conf[@]}" | cut -d. -f1 | sort -u | tr '\n' ' '
echo
