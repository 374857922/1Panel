#!/bin/sh
# Only use after independent outer archive authentication and safe extraction.
set -eu
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; export PATH
LC_ALL=C; export LC_ALL
die() { echo "ERROR: $*" >&2; exit 1; }
[ "$#" -eq 1 ] || exit 2
kit=$1
for tool in find awk cmp sort sha256sum realpath stat; do
    command -v "$tool" >/dev/null 2>&1 || die "Missing DEB bootstrap tool: $tool"
done
[ -d "$kit" ] && [ "$(realpath "$kit")" = "$kit" ] || die "Noncanonical media path"
p=$kit
while :; do
    [ "$(stat -c %u "$p")" = 0 ] || die "Non-root media ancestor: $p"
    bad=$(find "$p" -maxdepth 0 -perm /022 -print) || die "Cannot inspect $p"
    [ -z "$bad" ] || die "Writable media ancestor: $p"
    [ "$p" != / ] || break
    p=$(dirname "$p")
done
bad=$(find "$kit" \( -type l -o ! -user root -o -perm /022 -o \( ! -type f ! -type d \) -o \( -type f -links +1 \) \) -print -quit)
[ -z "$bad" ] || die "Unsafe media entry: $bad"
cd "$kit"
[ -f SHA256SUMS ] || die "No manifest"
# Canonical flat paths plus repo files only; no escaped names or traversal.
# Compare the actual manifest list against every on-disk file before hashing.
awk 'NF!=2 || length($1)!=64 || $1 ~ /[^a-f0-9]/ || $2 !~ /^\.\/([A-Za-z0-9_.+:%~-]+\/)*[A-Za-z0-9_.+:%~-]+$/ || $2 ~ /(^|\/)\.\.?(\/|$)/ && substr($2,3) ~ /(^|\/)\.\.?(\/|$)/ {exit 1}' SHA256SUMS || die "Invalid manifest path"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
find . -type f ! -path ./SHA256SUMS -print > "$tmp/unsorted"
sort "$tmp/unsorted" > "$tmp/actual"
awk '{print $2}' SHA256SUMS | sort > "$tmp/expected"
cmp "$tmp/actual" "$tmp/expected" || die "Media file coverage mismatch"
sha256sum --strict -c SHA256SUMS >/dev/null || die "Media integrity check failed"
echo "Media integrity OK"
