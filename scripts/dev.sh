#!/bin/bash
# Runs the app on this machine, rebuilding and restarting it when a source file
# changes. Arguments are passed to the app. Works with bash 3.2 and BSD tools.
# A DATABASE_URL already in the environment wins over the one in .env.
set -u
cd "$(dirname "$0")/.." || exit 1

preset=${DATABASE_URL-}
if [ -f .env ]; then
	set -a
	. ./.env
	set +a
fi
if [ -n "$preset" ]; then export DATABASE_URL="$preset"; fi

bin=data/dev/album # data/ is git-ignored
mkdir -p data/dev || exit 1
pid=

say() { echo "dev: $*" >&2; }

# Stops the app this script started, and nothing else.
stop_app() {
	[ -n "$pid" ] || return 0
	kill -TERM "$pid" 2>/dev/null
	# The app allows itself 8 seconds to shut down.
	i=0
	while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 100 ]; do
		sleep 0.1
		i=$((i + 1))
	done
	kill -KILL "$pid" 2>/dev/null
	wait "$pid" 2>/dev/null
	pid=
}

trap stop_app EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

# One line per watched file: modification time, size and name.
snapshot() {
	find . \( -path ./data -o -path ./.git \) -prune -o -type f \
		\( -name '*.go' -o -name '*.html' -o -name '*.css' -o -name '*.js' \
		-o -name '*.sql' -o -name go.mod -o -name go.sum \) \
		-exec stat -f '%Fm %z %N' {} + 2>/dev/null | sort -k 3
}

seen=
while :; do
	now=$(snapshot)
	if [ "$now" != "$seen" ]; then
		seen=$now
		say "building"
		if go build -o "$bin.new" ./cmd/album; then
			stop_app
			mv -f "$bin.new" "$bin" || exit 1
			"$bin" "$@" &
			pid=$!
			say "started (pid $pid); watching for changes"
		elif [ -n "$pid" ]; then
			say "build failed; the previous version is still running"
		else
			say "build failed; waiting for a change"
		fi
	elif [ -n "$pid" ] && ! kill -0 "$pid" 2>/dev/null; then
		wait "$pid"
		say "the app exited with status $?; waiting for a change"
		pid=
	fi
	sleep 1
done
