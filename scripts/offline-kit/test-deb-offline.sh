#!/bin/sh
# Integration fixture: real package manager, fake Docker/systemd only.
# The container is launched with --network none; no host paths are modified.
set -eu
# CI-only stubs live on the same trusted search path as local CLI installs.
mkdir -p /usr/local/bin
mkdir -p /run/systemd/system
cat >/usr/local/bin/docker <<'EOF'
#!/bin/sh
[ "$*" = "compose version" ]
EOF
chmod 755 /usr/local/bin/docker
if ! command -v systemctl >/dev/null; then
  printf '#!/bin/sh\nexit 0\n' >/usr/local/bin/systemctl
  chmod 755 /usr/local/bin/systemctl
fi
sources_hash() { find /etc/apt -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum; }
before=$(sources_hash)
status_before=$(sha256sum /var/lib/dpkg/status)
# Copy read-only CI artifact into a protected root-controlled location.
cp -a /kit /root/verified-kit
chown -R root:root /root/verified-kit
chmod -R go-w /root/verified-kit
chmod 700 /root/verified-kit
kit=/root/verified-kit
sh "$kit/check-media.sh" "$kit"
profile_file=PROFILE
if [ -f "$kit/HOST-PROFILE" ]; then profile_file=HOST-PROFILE; fi
printf x >> "$kit/$profile_file"
if sh "$kit/check-media.sh" "$kit"; then exit 1; fi
cp "/kit/$profile_file" "$kit/$profile_file"
[ "$status_before" = "$(sha256sum /var/lib/dpkg/status)" ]
plan=$(sh "$kit/dependencies.sh" --plan)
printf '%s\n' "$plan"
printf '%s\n' "$plan" | grep -q 'MISSING'
sh "$kit/dependencies.sh" --apply
sh "$kit/dependencies.sh" --plan | grep -q 'missing packages: none$'
sh "$kit/dependencies.sh" --apply
python3 -c 'import sqlite3, ssl'
command -v zip unzip curl ip ss
[ "$before" = "$(sources_hash)" ]
# Reject the wrong profile before making changes.
mkdir /wrong
cp "$kit/dependencies.sh" /wrong/
if [ "$profile_file" = HOST-PROFILE ]; then cp "$kit/host-profile.sh" /wrong/; fi
printf 'wrong\n' >"/wrong/$profile_file"
if sh /wrong/dependencies.sh --plan; then exit 1; fi

# Signed complete release kit preflight after actual dependency installation.
if [ -f "$kit/fleet-release.json" ]; then sh /tests/test-install-plan.sh "$kit"; fi
