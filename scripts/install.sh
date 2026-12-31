#!/usr/bin/env bash
# Puts seedflake on the PATH of a GitHub Actions job. action.yml runs this.
#
# To try it on your own computer:
#   INPUT_VERSION=v0.2.0 GITHUB_PATH=/dev/null bash scripts/install.sh
set -euo pipefail

fail() {
  echo "::error::$1"
  exit 1
}

# A new folder each time, so two uses in one job cannot mix up their versions.
dir=$(mktemp -d "${RUNNER_TEMP:-/tmp}/seedflake.XXXXXX")

if [ "$INPUT_VERSION" = source ]; then
  # setup-go sets GOTOOLCHAIN=local, which stops Go from fetching the version that
  # seedflake needs when the project under test uses an older one.
  cd "$(dirname "$0")/.."
  GOTOOLCHAIN=auto GOWORK=off go build -o "$dir/seedflake" ./cmd/seedflake
else
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "seedflake runs on Linux and macOS, not on $(uname -s)." ;;
  esac
  case "$(uname -m)" in
    x86_64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) fail "seedflake has no program for $(uname -m) processors." ;;
  esac

  url="https://github.com/AviK0928/seedflake/releases/download/$INPUT_VERSION"
  file="seedflake_${os}_$arch.tar.gz"
  for name in "$file" checksums.txt; do
    curl -fsSL --retry 3 -o "$dir/$name" "$url/$name" || fail "Could not download $url/$name"
  done

  # macOS and GitHub's Linux machines have shasum. Small containers may not.
  sha256="shasum -a 256"
  command -v shasum > /dev/null || sha256="sha256sum"
  (cd "$dir" && grep " $file\$" checksums.txt | $sha256 -c -) || fail "The checksum of $file is wrong."
  tar -xzf "$dir/$file" -C "$dir" seedflake
fi

echo "$dir" >> "$GITHUB_PATH"
"$dir/seedflake" --version