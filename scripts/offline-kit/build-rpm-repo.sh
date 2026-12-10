#!/bin/sh
# Only on a disposable connected vendor image with approved vendor repos.
set -eu
out=$1
mkdir -p "$out/repo"
sh "$(dirname "$0")/host-profile.sh" > "$out/HOST-PROFILE"
grep -qx family=rpm "$out/HOST-PROFILE"
dnf -y install dnf-plugins-core createrepo_c
dnf download --resolve --alldeps --destdir "$out/repo" \
  coreutils bash sed grep tar gzip iproute util-linux procps-ng python3 \
  curl openssl ca-certificates zip unzip findutils diffutils gawk iptables
set -- "$out"/repo/*.rpm
[ -f "$1" ]
# Require signatures from the builder's already trusted vendor keyring.
for pkg in "$@"; do
  rpmkeys --checksig "$pkg"
  rpmkeys -Kv "$pkg" | grep -Ei 'signature.*: OK' >/dev/null
done
createrepo_c "$out/repo"
