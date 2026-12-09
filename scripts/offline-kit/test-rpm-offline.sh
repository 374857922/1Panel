#!/bin/sh
# Real DNF transaction; Docker/systemd are fixture stubs only.
set -eu
mkdir -p /run/systemd/system /usr/local/bin
printf '#!/bin/sh\n[ "$*" = "compose version" ]\n' > /usr/local/bin/docker
chmod 755 /usr/local/bin/docker
if ! command -v systemctl >/dev/null; then
  printf '#!/bin/sh\nexit 0\n' > /usr/local/bin/systemctl
  chmod 755 /usr/local/bin/systemctl
fi
repo_hash() {
  /usr/bin/python3 - <<'PY'
import hashlib
from pathlib import Path
h=hashlib.sha256()
for p in sorted(Path("/etc/yum.repos.d").rglob("*")):
    if p.is_file():
        h.update(str(p).encode()+b"\0"+p.read_bytes()+b"\0")
print(h.hexdigest())
PY
}
before=$(repo_hash)
rpm -qa --qf '%{NAME} %{EPOCH} %{VERSION} %{RELEASE} %{ARCH}\n' | sort > /tmp/before-rpms
cp -a /kit /root/verified-kit
chown -R root:root /root/verified-kit
chmod -R go-w /root/verified-kit
chmod 700 /root/verified-kit
kit=/root/verified-kit
/usr/bin/python3 "$kit/check-media.py" "$kit"
# Wrong vendor fingerprint must fail without changing RPM state.
cp "$kit/HOST-PROFILE" /tmp/profile
printf 'tampered\n' >> "$kit/HOST-PROFILE"
if sh "$kit/dependencies-rpm.sh" --apply; then exit 1; fi
cp /tmp/profile "$kit/HOST-PROFILE"
printf x > "$kit/extra"
if /usr/bin/python3 "$kit/check-media.py" "$kit"; then exit 1; fi
rm "$kit/extra"
printf x >> "$kit/HOST-PROFILE"
if /usr/bin/python3 "$kit/check-media.py" "$kit"; then exit 1; fi
cp /tmp/profile "$kit/HOST-PROFILE"
plan=$(sh "$kit/dependencies-rpm.sh" --plan)
printf '%s\n' "$plan"
printf '%s\n' "$plan" | grep -q 'MISSING'
sh "$kit/dependencies-rpm.sh" --apply
sh "$kit/dependencies-rpm.sh" --plan | grep -q 'Missing packages: none$'
rpm -qa --qf '%{NAME} %{EPOCH} %{VERSION} %{RELEASE} %{ARCH}\n' | sort > /tmp/after-rpms
/usr/bin/python3 - <<'PY'
from pathlib import Path
before=set(Path("/tmp/before-rpms").read_text().splitlines())
after=set(Path("/tmp/after-rpms").read_text().splitlines())
assert before <= after, "Installed RPMs removed or replaced"
PY
sh "$kit/dependencies-rpm.sh" --apply
test "$before" = "$(repo_hash)"
python3 -c 'import sqlite3,ssl'
command -v zip unzip curl ip ss

# Signed complete release kit preflight after actual dependency installation.
if [ -f "$kit/fleet-release.json" ]; then sh /tests/test-install-plan.sh "$kit"; fi
