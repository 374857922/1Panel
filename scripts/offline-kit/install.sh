#!/bin/sh
# Run from verified/extracted kit. Outer SHA256 must be verified before executing.
set -eu
umask 077
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; export PATH
kit=$(cd "$(dirname "$0")" && pwd -P)
[ "$(id -u)" = 0 ] || { echo "Run as root"; exit 1; }
[ "$#" -eq 2 ] || { echo "usage: install.sh BASE_DIR PORT"; exit 2; }
base=$1; port=$2
case "$base" in /*) ;; *) exit 2;; esac
case "$base" in *[!a-zA-Z0-9_./-]*) exit 2;; esac
case "$port" in ''|*[!0-9]*) exit 2;; esac
[ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || exit 2
# Only fresh installations. Do not let dependency install mutate old hosts.
for p in /usr/local/bin/1pctl /usr/local/bin/1panel-core /usr/local/bin/1panel-agent /usr/local/sbin/fleet-agent /usr/local/sbin/fleet-updater /etc/1panel /etc/systemd/system/1panel-core.service.d /etc/systemd/system/1panel-agent.service.d /var/lib/1panel-fleet-releases /var/lib/1panel-fleet-upgrade-jobs /var/lib/1panel-fleet-upgrade-work /opt/1panel "$base/1panel"; do
  [ ! -e "$p" ] && [ ! -L "$p" ] || { echo "Existing panel state: $p"; exit 1; }
done
for u in 1panel-core.service 1panel-agent.service fleet-agent.service fleet-updater.service fleet-updater.timer; do
  [ "$(systemctl show "$u" -p LoadState --value)" = not-found ] || exit 1
done
if [ -f "$kit/HOST-PROFILE" ] && grep -qx family=rpm "$kit/HOST-PROFILE"; then
  /usr/bin/python3 "$kit/check-media.py" "$kit"
else
  sh "$kit/check-media.sh" "$kit"
fi
[ -d "$base" ] && [ "$(realpath "$base")" = "$base" ] || { echo "InstallDir must exist and be a canonical directory"; exit 1; }
# No implicit trusted-owner exception for a new installation.
p=$base
while :; do
  perm=$(stat -c %a "$p")
  [ "$(stat -c %u "$p")" = 0 ] && [ "$((0$perm & 022))" -eq 0 ] || { echo "InstallDir ancestor not root protected: $p"; exit 1; }
  [ "$p" != / ] || break
  p=$(dirname "$p")
done
if [ -f "$kit/HOST-PROFILE" ] && grep -qx family=rpm "$kit/HOST-PROFILE"; then
  sh "$kit/dependencies-rpm.sh" --apply
else
  sh "$kit/dependencies.sh" --apply
fi
listeners=$(ss -H -lnt "sport = :$port")
[ -z "$listeners" ] || { echo "Panel port already occupied"; exit 1; }
case "$(uname -m)" in x86_64) arch=amd64;; aarch64) arch=arm64;; *) exit 2;; esac
archive=$(cat "$kit/ARCHIVE")
case "$archive" in 1panel-fleet-linux-all-*.tar.gz) ;; *) exit 2;; esac
case "$archive" in */*) exit 2;; esac
sha=$(sha256sum "$kit/$archive" | cut -d ' ' -f1)
printf '%s  %s\n' e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391 "$kit/fleet-release.pub" | sha256sum -c -
work=$(mktemp -d /root/fleet-beta5.XXXXXXXX)
python3 "$kit/verify-offline.py" "$kit/$archive" --sha256 "$sha" --arch "$arch" --stage "$work/stage"
mkdir -m 700 "$work/cache"
"$work/stage/fleet-updater-linux-$arch" -cache "$work/cache" -pubkey-file "$kit/fleet-release.pub" -manifest "$kit/fleet-release.json" -archive "$kit/$archive" import > "$work/import.json"
python3 - "$work/import.json" <<'PY'
import json, sys
with open(sys.argv[1]) as f:
    manifest = json.load(f)
if manifest.get("version") != "v0.1.0-fleet-beta.5":
    raise SystemExit("Unexpected signed release version")
PY
# Install offline mode before either service can start.
for unit in 1panel-core 1panel-agent; do
  mkdir -p "/etc/systemd/system/$unit.service.d"
  printf '[Service]\nEnvironment=PANEL_OFFLINE=true\nEnvironment=PANEL_FLEET_RELEASE_OFFLINE=true\n' > "/etc/systemd/system/$unit.service.d/10-offline.conf"
done
sh "$work/stage/install-standalone.sh" --role core --base-dir "$base" --port "$port" --language zh
# Native initialization is asynchronous. Do not report success until both
# units, the socket, and the local panel HTTP endpoint respond.
ready=0
i=0
while [ "$i" -lt 90 ]; do
  if systemctl is-active --quiet 1panel-core.service &&
     systemctl is-active --quiet 1panel-agent.service &&
     test -S /etc/1panel/agent.sock &&
     curl --noproxy '*' -sS --max-time 2 -o /dev/null "http://127.0.0.1:$port/"; then
    ready=1; break
  fi
  i=$((i+1)); sleep 2
done
[ "$ready" -eq 1 ] || { echo "Panel not ready; inspect journalctl and retain $work"; exit 1; }
echo "Panel installed; verified stage retained at $work/stage."
echo "Enable HTTPS and restrict panel access. Follow the release-specific Updater instructions."
