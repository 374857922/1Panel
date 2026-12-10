#!/bin/sh
# Vendor-specific release metadata; never source /etc/os-release.
set -eu
LC_ALL=C; export LC_ALL
field() { sed -n "s/^$1=//p" /etc/os-release | head -n1 | sed 's/^"//;s/"$//'; }
id=$(field ID | tr '[:upper:]' '[:lower:]')
version=$(field VERSION_ID | tr '[:upper:]' '[:lower:]')
case "$id:$version" in
  kylin:10|kylin:v10) ;;
  uos:20|uos:20.*|uos:v20|uniontech:20|uniontech:20.*|uniontech:v20) ;;
  openeuler:22.03*|openeuler:24.03*) ;;
  anolis:23.4|opencloudos:9|opencloudos:9.*) ;;
  *) echo "Unsupported vendor/version: $id $version" >&2; exit 1;;
esac
case "$(uname -m)" in x86_64) arch=amd64;; aarch64) arch=arm64;; *) echo "Unsupported architecture" >&2; exit 1;; esac
if command -v rpm >/dev/null && command -v dnf >/dev/null && [ -f /var/lib/dpkg/status ]; then
  echo "Ambiguous package system" >&2; exit 1
elif command -v rpm >/dev/null && command -v dnf >/dev/null; then family=rpm
elif command -v dpkg >/dev/null && command -v apt-get >/dev/null && [ -f /var/lib/dpkg/status ]; then family=deb
else echo "Unsupported package manager" >&2; exit 1; fi
case "$id:$family" in kylin:rpm|openeuler:rpm|anolis:rpm|opencloudos:rpm|uos:rpm|uniontech:rpm|uos:deb|uniontech:deb) ;; *) exit 1;; esac
edition=server
case "$id" in
  uos|uniontech)
    [ -f /etc/os-version ] || { echo "UOS edition metadata missing" >&2; exit 1; }
    edition=$(sed -n 's/^EditionName=//p' /etc/os-version | head -n1 | tr '[:upper:]' '[:lower:]' | sed 's/^"//;s/"$//')
    grep -Eqi '^SystemName=.*server' /etc/os-version || { echo "UOS server required" >&2; exit 1; }
    case "$edition:$family" in a:rpm|e:rpm|d:deb) ;; *) echo "UOS edition/package system mismatch" >&2; exit 1;; esac
    ;;
esac
# Restrict Kylin to server, not desktop. The vendor build ID includes SP.
if [ "$id" = kylin ]; then
  if ! { cat /etc/os-release; cat /etc/kylin-release 2>/dev/null || :; } | grep -Eqi 'server'; then
    echo "Kylin Advanced Server V10 required" >&2; exit 1
  fi
fi
# Hash only public release metadata. Exact match is deliberate: do not mix
# SPs, vendor builds or UOS A/D/E repositories. No machine IDs or serials.
fingerprint=$(
  {
  for p in /etc/os-release /etc/kylin-release /etc/os-version /etc/openEuler-release /etc/anolis-release /etc/opencloudos-release /etc/uos-release /etc/redhat-release; do
    if [ -f "$p" ]; then printf '%s\n' "$p"; sha256sum < "$p"; fi
  done
  if [ "$id" = kylin ] && [ -f /etc/.kyinfo ]; then
    sed -n '/^dist_id[[:space:]]*=/p' /etc/.kyinfo
  fi
  } | sha256sum | cut -d ' ' -f1
)
printf '%s\n' "id=$id" "version=$version" "arch=$arch" "family=$family" "edition=$edition" "release_fingerprint=$fingerprint"
