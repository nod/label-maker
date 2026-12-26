#!/bin/sh
# Runs every test. The command-line tests wait on (simulated) Bluetooth scans,
# so each gets its own process and they all run at once.
cd "$(dirname "$0")" || exit 1
dir=$(mktemp -d) || exit 1
trap 'rm -rf "$dir"' EXIT
go vet ./... || exit 1
go test -race -c -o "$dir/cli.test" . || exit 1
go test -race ./internal/... >"$dir/internal.log" 2>&1 &
pids=$!
names=$("$dir/cli.test" -test.list .)
for t in $names; do
	"$dir/cli.test" -test.run "^$t\$" -test.v >"$dir/$t.log" 2>&1 &
	pids="$pids $!"
done
bad=0
for p in $pids; do wait "$p" || bad=1; done
if [ $bad = 0 ]; then
	cat "$dir/internal.log"
	grep -h '^--- ' "$dir"/*.log
else
	cat "$dir"/*.log
fi
exit $bad
