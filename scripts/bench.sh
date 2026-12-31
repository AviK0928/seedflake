#!/usr/bin/env bash
# Measures how long 20 runs take with 1, 2, 4 and 8 workers, and prints a table for
# the README.
#
#   scripts/bench.sh PROJECT [seedflake flags, such as --target ./pkg]
#
# Each setting is measured 3 times, and the table shows the middle value. The seeds
# are the same everywhere, so every setting does the same work.
set -euo pipefail

project=${1:?usage: scripts/bench.sh PROJECT [seedflake flags]}
shift
seedflake=${SEEDFLAKE:-seedflake}
runs=20
workers="1 2 4 8"

out=$(mktemp -d "${TMPDIR:-/tmp}/seedflake-bench.XXXXXX")
trap 'rm -rf "$out"' EXIT

# measure WORKERS RUNS [flags] prints the seconds that the report gives.
measure() {
  local workers=$1 runs=$2 status=0
  shift 2
  "$seedflake" run "$project" --runs "$runs" --workers "$workers" --seed 1 --out "$out/report" "$@" \
    > "$out/output" 2>&1 || status=$?
  if [ "$status" -eq 2 ]; then
    cat "$out/output" >&2
    exit 1
  fi
  if [ "$status" -ne 0 ]; then
    echo "warning: exit code $status with $workers workers: $(grep -m1 '^seedflake:' "$out/output" || true)" >&2
  fi
  sed -n 's/.*"duration_seconds": \([0-9.]*\).*/\1/p' "$out/report/report.json"
}

echo "Warming up, so that no setting pays for the first build." >&2
measure 1 2 "$@" > /dev/null

for round in 1 2 3; do
  for w in $workers; do
    seconds=$(measure "$w" "$runs" "$@")
    echo "round $round, $w workers: $seconds s" >&2
    echo "$seconds" >> "$out/$w"
  done
done

case "$(uname -s)" in
  Darwin) echo "$(sysctl -n machdep.cpu.brand_string), $(sysctl -n hw.ncpu) cores ($(sysctl -n hw.perflevel0.physicalcpu) fast), $(($(sysctl -n hw.memsize) / 1073741824)) GB, macOS $(sw_vers -productVersion)" ;;
  *) echo "$(nproc) cores, $(uname -sm)" ;;
esac
"$seedflake" --version
echo
echo "| Workers | Time for $runs runs | Speed-up | Runs a minute |"
echo "|---|---|---|---|"
for w in $workers; do
  middle=$(sort -n "$out/$w" | sed -n 2p)
  [ "$w" = 1 ] && base=$middle
  awk -v w="$w" -v t="$middle" -v b="$base" -v n="$runs" \
    'BEGIN { printf "| %d | %.1f s | %.1fx | %.0f |\n", w, t, b / t, n * 60 / t }'
done