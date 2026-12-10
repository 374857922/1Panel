#!/bin/sh
# Run from verified/extracted kit. Outer SHA256 must be verified before executing.
set -eu
umask 077
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; export PATH
kit=$(cd "$(dirname "$0")" && pwd -P)
[ "$(id -u)" = 0 ] || { echo "Run as root"; exit 1; }
mode=apply
if [ "${1:-}" = --plan ]; then
  mode=plan
  shift
fi
[ "$#" -ge 2 ] && [ "$#" -le 3 ] || { echo "usage: install.sh [--plan] BASE_DIR PORT [--with-docker]"; exit 2; }
docker_mode=${3:-}
case "$docker_mode" in ""|--with-docker) ;; *) exit 2;; esac
phase=preflight
trap 'rc=$?; if [ "$rc" -ne 0 ]; then printf "Installation stopped in phase %s (exit %s)\n" "$phase" "$rc" >&2; fi' EXIT
base=$1; port=$2
case "$base" in /*) ;; *) exit 2;; esac
case "$base" in *[!a-zA-Z0-9_./-]*) exit 2;; esac
case "$port" in ''|0*|*[!0-9]*) exit 2;; esac
[ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || exit 2
# Only fresh installations. Do not let dependency install mutate old hosts.
for p in /usr/local/bin/1pctl /usr/local/bin/1panel-core /usr/local/bin/1panel-agent /usr/local/sbin/fleet-agent /usr/local/sbin/fleet-updater /etc/1panel /etc/systemd/system/1panel-core.service.d /etc/systemd/system/1panel-agent.service.d /usr/local/lib/1panel-fleet /var/lib/1panel-fleet-install /var/lib/1panel-fleet-legacy-migration /var/lib/1panel-fleet-releases /var/lib/1panel-fleet-upgrade-jobs /var/lib/1panel-fleet-upgrade-work /opt/1panel "$base/1panel"; do
  [ ! -e "$p" ] && [ ! -L "$p" ] || { echo "Existing panel state: $p"; exit 1; }
done
for u in 1panel-core.service 1panel-agent.service fleet-agent.service fleet-updater.service fleet-updater.timer; do
  load=$(systemctl show "$u" -p LoadState --value) || [ "$load" = not-found ] || exit 1
  [ "$load" = not-found ] || exit 1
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
case "$(uname -m)" in x86_64) arch=amd64;; aarch64) arch=arm64;; *) exit 2;; esac
archive=$(cat "$kit/ARCHIVE")
case "$archive" in 1panel-fleet-linux-all-*.tar.gz) ;; *) exit 2;; esac
case "$archive" in */*) exit 2;; esac
[ -f "$kit/$archive" ] && [ -f "$kit/fleet-release.json" ] && [ -f "$kit/fleet-release.pub" ] ||
  { echo "Signed Fleet release files are missing" >&2; exit 1; }
# Use procfs before installing dependencies; a minimal host may lack ss.
hex_port=$(printf '%04X' "$port")
set -- /proc/net/tcp
if [ -r /proc/net/tcp6 ]; then set -- "$@" /proc/net/tcp6; fi
listeners=$(awk -v port="$hex_port" 'FNR>1 && substr($2,length($2)-3)==port && $4=="0A" {print $2}' "$@")
[ -z "$listeners" ] || { echo "Panel port already occupied" >&2; exit 1; }
archive_kib=$(( ($(stat -c %s "$kit/$archive") + 1023) / 1024 ))
for disk in /root "$base"; do
  available=$(df -Pk "$disk" | awk 'END {print $4}')
  case "$available" in ''|*[!0-9]*) echo "Cannot check free space: $disk" >&2; exit 1;; esac
  [ "$available" -ge "$((2 * archive_kib + 524288))" ] ||
    { echo "Insufficient free space for Fleet staging and installation: $disk" >&2; exit 1; }
done
if [ -z "$docker_mode" ]; then
  sh "$kit/docker-runtime.sh" --check
  docker_kind=reuse
else
  docker_kind=$(sh "$kit/docker-runtime.sh" --plan)
fi
if [ -f "$kit/HOST-PROFILE" ] && grep -qx family=rpm "$kit/HOST-PROFILE"; then
  dependencies=dependencies-rpm.sh
else
  dependencies=dependencies.sh
fi
printf 'Fleet preflight: arch=%s port=%s Docker=%s\n' "$arch" "$port" "$docker_kind"
sh "$kit/$dependencies" --plan "$docker_mode"
if [ "$mode" = plan ]; then
  echo "Preflight passed. Release signature verification runs before Docker or panel installation."
  exit 0
fi
phase=dependencies
sh "$kit/$dependencies" --apply "$docker_mode"
phase=release-verification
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
if manifest.get("version") != "v0.1.5-fleet-beta.5":
    raise SystemExit("Unexpected signed release version")
PY
if [ "$docker_mode" = --with-docker ]; then
  phase=docker
  sh "$kit/docker-runtime.sh" --install
fi
# Use the managed installer to configure HTTPS and the independent Updater.
# Its persistent journal allows recovery with the same signed release.
phase=panel
python3 "$work/stage/fleet-install.py" --verifier "$work/stage/fleet-updater-linux-$arch" \
  --bundle "$kit/$archive" --manifest "$kit/fleet-release.json" --public-key "$kit/fleet-release.pub" \
  --base-dir "$base" --port "$port" --offline --fresh-only --yes
echo "Verified stage retained at $work/stage; use sudo 1pctl user-info."
