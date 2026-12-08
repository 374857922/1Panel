#!/bin/sh
# Run from verified/extracted kit. Outer SHA256 must be verified before executing.
set -eu
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin; export PATH
kit=$(cd "$(dirname "$0")" && pwd -P)
[ "$(id -u)" = 0 ] || { echo "Run as root"; exit 1; }
[ "$#" -eq 2 ] || { echo "usage: install.sh BASE_DIR PORT"; exit 2; }
base=$1; port=$2
case "$base" in /*) ;; *) exit 2;; esac
case "$base" in *[!a-zA-Z0-9_./-]*) exit 2;; esac
case "$port" in ''|*[!0-9]*) exit 2;; esac
[ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || exit 2
# Only fresh installations. Do not let dependency install mutate old hosts.
for p in /usr/local/bin/1pctl /usr/local/bin/1panel-core /usr/local/bin/1panel-agent /etc/1panel "$base/1panel"; do
  [ ! -e "$p" ] && [ ! -L "$p" ] || { echo "Existing panel state: $p"; exit 1; }
done
for u in 1panel-core.service 1panel-agent.service fleet-agent.service; do
  [ "$(systemctl show "$u" -p LoadState --value)" = not-found ] || exit 1
done
[ "$(stat -c %u "$kit")" = 0 ] || { echo "Kit must be root owned"; exit 1; }
[ -z "$(find "$kit" \( -type l -o ! -user root -o -perm /022 \) -print -quit)" ] || { echo "Unsafe kit contents"; exit 1; }
(cd "$kit" && sha256sum -c SHA256SUMS)
sh "$kit/dependencies.sh" --apply
case "$(uname -m)" in x86_64) arch=amd64;; aarch64) arch=arm64;; *) exit 2;; esac
archive=$(cat "$kit/ARCHIVE")
case "$archive" in 1panel-fleet-linux-all-*.tar.gz) ;; *) exit 2;; esac
case "$archive" in */*) exit 2;; esac
sha=$(sha256sum "$kit/$archive" | cut -d ' ' -f1)
printf '%s  %s\n' e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391 "$kit/fleet-release.pub" | sha256sum -c -
work=$(mktemp -d /root/fleet-beta5.XXXXXXXX)
python3 "$kit/verify-offline.py" "$kit/$archive" --sha256 "$sha" --arch "$arch" --stage "$work/stage"
mkdir -m 700 "$work/cache"
"$work/stage/fleet-updater-linux-$arch" -cache "$work/cache" -pubkey-file "$kit/fleet-release.pub" -manifest "$kit/fleet-release.json" -archive "$kit/$archive" import
# Install offline mode before either service can start.
for unit in 1panel-core 1panel-agent; do
  mkdir -p "/etc/systemd/system/$unit.service.d"
  printf '[Service]\nEnvironment=PANEL_OFFLINE=true\nEnvironment=PANEL_FLEET_RELEASE_OFFLINE=true\n' > "/etc/systemd/system/$unit.service.d/10-offline.conf"
done
sh "$work/stage/install-standalone.sh" --role core --base-dir "$base" --port "$port" --language zh
systemctl is-active 1panel-core.service
systemctl is-active 1panel-agent.service
test -S /etc/1panel/agent.sock
echo "Panel installed; verified stage retained at $work/stage."
echo "Enable HTTPS and restrict panel access. Follow the release-specific Updater instructions."
