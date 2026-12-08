#!/bin/sh
# Run on a disposable native-architecture CI host with Docker.
# Supply an operator-approved official OCI digest; never use random mirrors.
set -eu
[ "$#" -eq 3 ] || { echo "usage: $0 VENDOR_IMAGE@sha256:DIGEST kylin|uos rpm|deb"; exit 2; }
image=$1; vendor=$2; family=$3
case "$vendor:$family" in kylin:rpm|uos:rpm|uos:deb) ;; *) exit 2;; esac
case "$image" in *@sha256:*) ;; *) echo "Pinned image digest required"; exit 2;; esac
digest=${image##*@sha256:}
[ "${#digest}" = 64 ] || exit 2
case "$digest" in *[!0-9a-f]*) exit 2;; esac
root=$(cd "$(dirname "$0")" && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
mkdir "$tmp/kit"
docker pull "$image"
# No repository rewrite; use the vendor image's approved repositories.
docker run --rm --entrypoint /bin/sh -v "$root:/scripts:ro" "$image" /scripts/host-profile.sh > "$tmp/profile"
case "$vendor" in
  kylin) grep -qx id=kylin "$tmp/profile";;
  uos) grep -Eq '^id=(uos|uniontech)$' "$tmp/profile";;
esac
grep -qx "family=$family" "$tmp/profile"
# Keep connected baseline preparation separate from the disconnected test.
tag="fleet-vendor-fixture-$$"
if [ "$family" = rpm ]; then
  docker build --build-arg BASE="$image" -t "$tag" -f - "$tmp" <<'EOF'
ARG BASE
FROM ${BASE}
RUN dnf -y upgrade && dnf clean all
EOF
  builder=build-rpm-repo.sh
  tester=test-rpm-offline.sh
else
  docker build --build-arg BASE="$image" -t "$tag" -f - "$tmp" <<'EOF'
ARG BASE
FROM ${BASE}
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get upgrade -y && rm -rf /var/lib/apt/lists/*
EOF
  builder=build-deb-repo.sh
  tester=test-deb-offline.sh
fi
docker run --rm --entrypoint /bin/sh -e FLEET_VENDOR_PROFILE=1 -v "$root:/scripts:ro" -v "$tmp/kit:/kit" "$tag" "/scripts/$builder" /kit
# Docker builder may have created root-owned files. Copy scripts as the CI user.
sudo chown -R "$(id -u):$(id -g)" "$tmp/kit"
cp "$root/host-profile.sh" "$root/dependencies.sh" "$root/dependencies-rpm.sh" "$root/rpm-transaction.py" "$root/check-media.sh" "$root/check-media.py" "$tmp/kit/"
(cd "$tmp/kit" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
docker run --rm --network none --cap-add SYS_ADMIN --security-opt seccomp=unconfined \
  --entrypoint /bin/sh -v "$root:/tests:ro" -v "$tmp/kit:/kit:ro" "$tag" "/tests/$tester"
echo "Vendor dependency smoke test passed (not real systemd/VM acceptance): $vendor $family"
