#!/bin/sh
# Records what the Gradle init script writes, for the parser tests. Run it again
# after changing the script or upgrading Gradle or JUnit:
#
#   sh internal/adapter/java/testdata/record-gradle.sh
#
# The tests fail on purpose.

cd "$(dirname "$0")" || exit 1
here=$PWD
work=$(mktemp -d) || exit 1
trap 'rm -rf "$work"' EXIT
cp -R src "$work/project"
cp ../seedflake.init.gradle "$work"
echo '{"maxText": 2000, "properties": {}}' >"$work/settings.json"
cd "$work/project" || exit 1
mkdir -p "$here/gradle"

# record NAME TASK... keeps the events and what Gradle printed as errors.
record() {
	name=$1
	shift
	rm -f "$work/events.jsonl"
	gradle --init-script "$work/seedflake.init.gradle" --console=plain --no-daemon \
		--continue --no-build-cache "$@" >"$work/out" 2>"$here/gradle/$name.stderr"
	if [ ! -s "$work/events.jsonl" ]; then
		cat "$work/out" "$here/gradle/$name.stderr"
		exit 1
	fi
	mv "$work/events.jsonl" "$here/gradle/$name.jsonl"
	echo "$name: $(wc -l <"$here/gradle/$name.jsonl") events"
}

record outcomes :core:test :legacy:test
record crash :crash:test