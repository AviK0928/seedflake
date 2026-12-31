#!/bin/sh
# Records what the pytest plugin writes, for the parser tests. Run it again after
# changing the plugin or upgrading pytest:
#
#   PYTHON=examples/python-flaky/.venv/bin/python \
#       sh internal/adapter/python/testdata/record.sh
#
# The tests fail on purpose, so pytest's exit code is ignored.

case ${PYTHON:=python3} in
/* | python3) ;;
*) PYTHON=$PWD/$PYTHON ;;
esac
cd "$(dirname "$0")" || exit 1
here=$PWD
scratch=$(mktemp -d) || exit 1
trap 'rm -rf "$scratch"' EXIT
cp ../seedflake_plugin.py "$scratch"
export PYTHONPATH="$scratch" PYTHONHASHSEED=1 PYTHONDONTWRITEBYTECODE=1

# record FILE FOLDER TEST... starts pytest and waits until it ends, or until a
# test hangs. Then it stops pytest as seedflake does, with SIGTERM.
record() {
	file=$1
	cd "$here/src/$2" || exit 1
	shift 2
	printf '{"seed": 5, "project": "/project", "workspace": "%s"}' "$PWD" >"$scratch/settings.json"
	rm -f "$scratch/events.jsonl"
	"$PYTHON" -m pytest -p seedflake_plugin -p no:cacheprovider "$@" >"$scratch/out" 2>&1 &
	pid=$!
	tries=0
	while kill -0 $pid 2>/dev/null && [ $tries -lt 5 ]; do
		sleep 1
		tries=$((tries + 1))
	done
	kill -TERM $pid 2>/dev/null
	wait $pid 2>/dev/null
	# Keep the paths on your machine out of the recordings.
	sed -e "s#$PWD#/project#g" -e "s#$HOME#/home#g" "$scratch/events.jsonl" >"$here/$file"
	echo "$file: $(wc -l <"$here/$file") lines"
}

record outcomes.jsonl outcomes
record collect.jsonl collect
record hang.jsonl hang test_hang.py::test_quick test_hang.py::test_hangs
record hang_teardown.jsonl hang test_hang.py::test_hangs_in_teardown
record crash.jsonl crash