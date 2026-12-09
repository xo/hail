# A script that writes files from templates: here-documents, eval of
# variables, read -d '' and printf.
service=web port=8080 user=www replicas=3
declare -a envs=(dev stage prod)
for env in "${envs[@]}"; do
	case $env in prod) replicas=5 ;; *) replicas=1 ;; esac
	cat > "$env.yaml" <<YAML
name: $service-$env
port: $(( port + ${#env} ))
user: "$user"
replicas: $replicas
labels:
$(for k in app tier env; do printf '  %s: %s\n' "$k" "${service}-$k"; done)
YAML
done
cat prod.yaml
head -2 dev.yaml stage.yaml
read -r -d '' unit <<'UNIT'
[Unit]
Description=@NAME@ service
[Service]
ExecStart=/usr/bin/@NAME@ --port @PORT@
User=@USER@
UNIT
render() {
	local t=$1 k v
	shift
	for kv; do
		k=${kv%%=*} v=${kv#*=}
		t=${t//@$k@/$v}
	done
	printf '%s\n' "$t"
}
render "$unit" NAME=web PORT=8080 USER=www
render "$unit" NAME=api PORT=9090 USER=api | grep ExecStart
tpl='Hello ${name}, you have $count new ${things}.'
for name in ana ben; do
	count=${#name} things=messages
	eval "echo \"$tpl\""
done
cat <<-EOF2
	tabs are stripped
		but only leading ones
	value=$service
EOF2
cat <<'EOF3'
no $expansion here `date`
EOF3
for (( i = 0; i < 1000; i++ )); do
	out=$(render "$unit" NAME="svc$i" PORT=$(( 8000 + i )) USER=u)
done
echo "${out//$'\n'/|}"
