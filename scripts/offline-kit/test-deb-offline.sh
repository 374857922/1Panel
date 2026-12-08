#!/bin/sh
# Integration fixture: real package manager, fake Docker/systemd only.
# The container is launched with --network none; no host paths are modified.
set -eu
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
before=$(sha256sum /etc/apt/sources.list 2>/dev/null || true)
plan=$(sh /kit/dependencies.sh --plan)
printf '%s\n' "$plan"
printf '%s\n' "$plan" | grep -q 'MISSING'
sh /kit/dependencies.sh --apply
sh /kit/dependencies.sh --plan | grep -q 'missing packages: none$'
sh /kit/dependencies.sh --apply
python3 -c 'import sqlite3, ssl'
command -v zip unzip curl ip ss
[ "$before" = "$(sha256sum /etc/apt/sources.list 2>/dev/null || true)" ]
# Reject the wrong profile before making changes.
mkdir /wrong
cp /kit/dependencies.sh /wrong/
printf 'wrong\n' >/wrong/PROFILE
if sh /wrong/dependencies.sh --plan; then exit 1; fi
