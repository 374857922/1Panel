#!/bin/sh
# Native architecture, real signed bundle and Python; systemd is a fixture only.
set -eu
kit=$1
[ -f "$kit/fleet-release.json" ] || exit 0
# Only the full release path supplies the new-version manifest; old branch is unchanged.
arch=$(uname -m)
case "$arch" in x86_64) arch=amd64;; aarch64) arch=arm64;; *) exit 2;; esac
work=$(mktemp -d /root/fleet-plan.XXXXXXXX)
trap 'rm -rf "$work"' EXIT HUP INT TERM
archive=$(cat "$kit/ARCHIVE")
sha=$(sha256sum "$kit/$archive" | cut -d ' ' -f1)
printf '%s  %s\n' e3e2556f3b1a91d3f6bd974133fbce668b1650f0dfc5945b0b8bc9bc4a03f391 "$kit/fleet-release.pub" | sha256sum -c -
python3 "$kit/verify-offline.py" "$kit/$archive" --sha256 "$sha" --arch "$arch" --stage "$work/stage"
mkdir "$work/bin"
printf '#!/bin/sh\nprintf "not-found\\n"\nexit 1\n' > "$work/bin/systemctl"
chmod 755 "$work/bin/systemctl"
PATH="$work/bin:$PATH" python3 "$work/stage/fleet-install.py" --verifier "$work/stage/fleet-updater-linux-$arch" --bundle "$kit/$archive" --manifest "$kit/fleet-release.json" --public-key "$kit/fleet-release.pub" --base-dir /var/lib --port 18080 --host 127.0.0.1 --offline --fresh-only --plan > "$work/plan.json"
python3 - "$work/plan.json" "$arch" <<'PY'
import json,sys
with open(sys.argv[1]) as f:
    plan=json.load(f)
assert plan["version"] == "v0.1.5-fleet-beta.5"
assert plan["arch"] == sys.argv[2] and plan["offline"] is True and plan["role"] == "core"
PY
echo 'Signed native installer offline preflight passed (systemd fixture)'
