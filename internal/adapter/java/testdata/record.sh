#!/bin/sh
# Records real JUnit XML reports for the parser tests. Run it again after
# upgrading Surefire or JUnit:
#
#   sh internal/adapter/java/testdata/record.sh
#
# The tests fail on purpose. Reruns are on, to get a test that fails once and
# then passes.

cd "$(dirname "$0")" || exit 1
here=$PWD
work=$(mktemp -d) || exit 1
trap 'rm -rf "$work"' EXIT
cp -R src/. "$work"
cd "$work" || exit 1
mvn --batch-mode -Dstyle.color=never -Dmaven.test.failure.ignore=true \
	-Dsurefire.rerunFailingTestsCount=1 test >out 2>&1 || {
	cat out
	exit 1
}

for module in core legacy; do
	mkdir -p "$here/reports/$module"
	for report in "$module"/target/surefire-reports/TEST-*.xml; do
		# The properties describe your machine. Keep only the JUnit version.
		sed -e '/<property /{/junit-jupiter-engine-/!d;s/value=".*\(junit-jupiter-engine-[^:"]*\.jar\).*"/value="\1"/;}' \
			"$report" >"$here/reports/$module/$(basename "$report")"
	done
done
cd "$here" && find reports -name '*.xml' | sort