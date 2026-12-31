#!/bin/sh
# Records real "go test -json" output for the parser tests. Run it again after
# upgrading Go to see whether the format changed:
#
#   sh internal/adapter/golang/testdata/record.sh
#
# The packages fail on purpose, so go test's exit code is ignored. -trimpath
# keeps the paths on your machine out of the recordings.

cd "$(dirname "$0")" || exit 1

record() {
	file=$1
	shift
	go test -json -trimpath -count=1 -shuffle=1 "$@" >"$file"
	echo "$file: $(wc -l <"$file") lines"
}

record mixed.json ./src/mixed
record compile.json ./src/compile ./src/mixed
record hang.json -timeout=1s ./src/hang
record crash.json ./src/crash ./src/panics ./src/parallel ./src/outside