#!/bin/sh
# Run on a CONNECTED disposable container of the exact target OS/architecture.
# Build a complete dependency closure independent of the builder's installed packages.
set -eu
export DEBIAN_FRONTEND=noninteractive
out=$1
mkdir -p "$out/repo"
apt-get update
apt-get install -y --no-install-recommends dpkg-dev ca-certificates
status=$(mktemp)
trap 'rm -f "$status"' EXIT
mkdir -p "$out/repo/partial"
apt-get -y --download-only --no-install-recommends \
  -o "Dir::State::status=$status" \
  -o "Dir::Cache::archives=$out/repo" \
  install coreutils bash sed grep tar gzip iproute2 util-linux mount findutils diffutils procps \
  python3 curl openssl ca-certificates zip unzip
rm -rf "$out/repo/partial" "$out/repo/lock"
(cd "$out/repo" && dpkg-scanpackages --multiversion . /dev/null > Packages)
test -s "$out/repo/Packages"
gzip -n -c "$out/repo/Packages" > "$out/repo/Packages.gz"
