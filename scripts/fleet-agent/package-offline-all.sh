#!/bin/sh
# Package a universal (linux/amd64 + linux/arm64) standalone offline bundle
# for both Fleet Core and Managed Agent nodes.
set -eu
umask 022
if [ "$#" -ne 2 ]; then
    echo "Usage: $0 EXPECTED_AMD64_KVM_SHA256 EXPECTED_ARM64_KVM_SHA256" >&2
    exit 2
fi
expected_amd64=$1
expected_arm64=$2
for h in "$expected_amd64" "$expected_arm64"; do
    case "$h" in ''|*[!0-9a-f]*) echo "Expected lowercase 64-char KVM SHA-256" >&2; exit 2;; esac
    [ "${#h}" -eq 64 ] || exit 2
done
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$root"
for pair in "amd64:$expected_amd64" "arm64:$expected_arm64"; do
    arch=${pair%%:*}
    expected=${pair#*:}
    helper="agent/utils/vm/helper/bin/1panel-kvm-$arch"
    [ -s "$helper" ] && [ ! -L "$helper" ] || { echo "Missing KVM helper: $helper" >&2; exit 1; }
    printf '%s  %s\n' "$expected" "$helper" | sha256sum -c -
done
[ -s core/cmd/server/web/index.html ] && [ -d core/cmd/server/web/assets ] || { echo "Build frontend first." >&2; exit 1; }
find core/cmd/server/web/assets -type f -name '*.js' -size +1024c -print -quit | grep -q . || { echo "No actual frontend JS assets." >&2; exit 1; }

rev=$(git rev-parse HEAD)
release_version=${FLEET_RELEASE_VERSION:-}
mkdir -p build/offline dist
stage=$(mktemp -d "$root/build/offline/.stage-all.XXXXXX")
trap 'rm -rf "$stage"' EXIT HUP INT TERM

(
    cd "$root/core"
    for arch in amd64 arm64; do
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "-s -w -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetReleaseVersion=$release_version -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildRevision=$rev" -o "$stage/1panel-core-linux-$arch" ./cmd/server
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "-s -w -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildVersion=$rev -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetReleaseVersion=$release_version -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildRevision=$rev" -o "$stage/fleet-agent-linux-$arch" ./cmd/fleet-agent
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' -o "$stage/fleet-ca-linux-$arch" ./cmd/fleet-ca
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "-s -w -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetReleaseVersion=$release_version -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildRevision=$rev" -o "$stage/fleet-updater-linux-$arch" ./cmd/fleet-updater
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' -o "$stage/fleet-release-linux-$arch" ./cmd/fleet-release
    done
)
(
    cd "$root/agent"
    for arch in amd64 arm64; do
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' -o "$stage/1panel-agent-linux-$arch" ./cmd/server
    done
)
cp scripts/fleet-agent/*.sh scripts/fleet-agent/*.service scripts/fleet-agent/*.conf scripts/fleet-agent/*.timer "$stage/"
cp scripts/fleet-agent/verify-offline.py scripts/fleet-agent/native-upgrade-snapshot.py scripts/fleet-agent/native-upgrade-transaction.py scripts/fleet-agent/fleet-updater-runner.py scripts/fleet-agent/install-updater.py scripts/fleet-agent/upgrade-updater.py scripts/fleet-agent/migrate-legacy.py "$stage/"
cp scripts/fleet-agent/fleet-install.py "$stage/"
cp docs/fleet/OFFLINE.md "$stage/README.md"
cp docs/fleet/BETA3_INSTALL.md "$stage/BETA3_INSTALL.md"
printf 'revision=%s\nplatform=linux/all (amd64+arm64)\nkvm_amd64_sha256=%s\nkvm_arm64_sha256=%s\n' "$rev" "$expected_amd64" "$expected_arm64" > "$stage/BUILD-INFO"
(
    cd "$stage"
    sha256sum 1panel-core-linux-* 1panel-agent-linux-* fleet-agent-linux-* fleet-ca-linux-* fleet-updater-linux-* fleet-release-linux-* *.sh *.service *.conf *.timer *.py README.md BETA3_INSTALL.md BUILD-INFO > SHA256SUMS
    tar -czf "$root/dist/1panel-fleet-linux-all-$rev.tar.gz" .
)
sha256sum "dist/1panel-fleet-linux-all-$rev.tar.gz" > "dist/1panel-fleet-linux-all-$rev.tar.gz.sha256"
bootstrap=$(mktemp -d "$root/build/offline/.fleet-install.XXXXXX")
trap 'rm -rf "$stage" "$bootstrap"' EXIT HUP INT TERM
cp scripts/fleet-agent/fleet-install.py "$bootstrap/__main__.py"
cp scripts/fleet-agent/verify-offline.py "$bootstrap/"
cp "$stage"/fleet-updater-linux-* "$bootstrap/"
python3 -m zipapp -c "$bootstrap" -o "$root/dist/fleet-install.pyz"
