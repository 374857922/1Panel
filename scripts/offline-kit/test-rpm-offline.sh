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
repo_hash() { find /etc/yum.repos.d -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum; }
before=$(repo_hash)
rpm -qa --qf '%{NAME} %{EPOCH} %{VERSION} %{RELEASE} %{ARCH}\n' | sort > /tmp/before-rpms
cp -a /kit /root/verified-kit
chown -R root:root /root/verified-kit
chmod -R go-w /root/verified-kit
chmod 700 /root/verified-kit
kit=/root/verified-kit
sh "$kit/check-media.sh" "$kit"
# Wrong vendor fingerprint must fail without changing RPM state.
cp "$kit/HOST-PROFILE" /tmp/profile
printf 'tampered\n' >> "$kit/HOST-PROFILE"
if sh "$kit/dependencies-rpm.sh" --apply; then exit 1; fi
cp /tmp/profile "$kit/HOST-PROFILE"
plan=$(sh "$kit/dependencies-rpm.sh" --plan)
printf '%s\n' "$plan"
printf '%s\n' "$plan" | grep -q 'MISSING'
sh "$kit/dependencies-rpm.sh" --apply
sh "$kit/dependencies-rpm.sh" --plan | grep -q 'Missing packages: none$'
rpm -qa --qf '%{NAME} %{EPOCH} %{VERSION} %{RELEASE} %{ARCH}\n' | sort > /tmp/after-rpms
test -z "$(comm -23 /tmp/before-rpms /tmp/after-rpms)"
sh "$kit/dependencies-rpm.sh" --apply
test "$before" = "$(repo_hash)"
python3 -c 'import sqlite3,ssl'
command -v zip unzip curl ip ss
