# A script that makes a report from files of comma separated values with
# cut, sort, join, paste and comm.
cat > people.csv <<'DATA'
1,ana,eng
2,ben,ops
3,cid,eng
4,dee,sales
5,eve,eng
6,fay,ops
7,gus,sales
8,hal,eng
DATA
cat > hours.csv <<'DATA'
1,2026-12-01,7
2,2026-12-01,8
3,2026-12-01,6
1,2026-12-02,9
5,2026-12-02,8
6,2026-12-02,4
8,2026-12-02,7
3,2026-12-03,8
4,2026-12-03,5
5,2026-12-03,6
9,2026-12-03,3
DATA
echo "== teams"
cut -d, -f3 people.csv | sort | uniq -c
echo "== hours by person"
sort -t, -k1,1 hours.csv > hours.sorted
sort -t, -k1,1 people.csv > people.sorted
join -t, people.sorted hours.sorted | sort -t, -k1,1n -k4,4 | head -6
echo "== totals"
declare -A total
while IFS=, read -r id day h; do (( total[$id] += h )); done < hours.csv
for id in $(printf '%s\n' "${!total[@]}" | sort -n); do echo "$id ${total[$id]}"; done | sort -k2,2nr -k1n | head -4
echo "== no hours"
cut -d, -f1 people.csv | sort > ids.people
cut -d, -f1 hours.csv | sort -u > ids.hours
comm -23 ids.people ids.hours | tr '\n' ' '; echo
echo "== unknown ids"
comm -13 ids.people ids.hours
echo "== side by side"
cut -d, -f2 people.csv | head -4 > names
cut -d, -f3 people.csv | head -4 > teams
paste -d: names teams
paste -s -d, names
echo "== by day"
cut -d, -f2 hours.csv | sort | uniq -c | sort -k2
sort -t, -k3,3nr -k1,1n hours.csv | head -3
join -t, -v 2 people.sorted hours.sorted
