#!/bin/sh
# Package real community binaries for an EXISTING 1Panel installation.
# This is deliberately not a fresh system installer.
set -eu
umask 022
if [ "$#" -ne 2 ]; then echo "Usage: $0 amd64|arm64 EXPECTED_KVM_SHA256" >&2; exit 2; fi
arch=$1
expected=$2
case "$arch" in amd64|arm64) ;; *) exit 2;; esac
case "$expected" in ''|*[!0-9a-f]*) echo "Expected independently verified lowercase KVM SHA-256" >&2; exit 2;; esac
[ "${#expected}" -eq 64 ] || exit 2
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$root"
helper="agent/utils/vm/helper/bin/1panel-kvm-$arch"
[ -s "$helper" ] && [ ! -L "$helper" ] || { echo "Provide the genuine KVM helper before packaging." >&2; exit 1; }
printf '%s  %s\n' "$expected" "$helper" | sha256sum -c -
# A fresh build must contain actual Vite outputs; never package CI fixtures.
[ -s core/cmd/server/web/index.html ] && [ -d core/cmd/server/web/assets ] || { echo "Build frontend first." >&2; exit 1; }
find core/cmd/server/web/assets -type f -name '*.js' -size +1024c -print -quit | grep -q . || { echo "No actual frontend JS assets." >&2; exit 1; }
rev=$(git rev-parse HEAD)
mkdir -p build/offline dist
stage=$(mktemp -d "$root/build/offline/.stage-$arch.XXXXXX")
trap 'rm -rf "$stage"' EXIT HUP INT TERM
(
    cd "$root/core"
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' -o "$stage/1panel-core" ./cmd/server
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "-s -w -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildVersion=$rev -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildRevision=$rev" -o "$stage/fleet-agent" ./cmd/fleet-agent
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildVersion=$rev -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildRevision=$rev" -o "$stage/fleet-agent-linux-amd64" ./cmd/fleet-agent
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildVersion=$rev -X github.com/1Panel-dev/1Panel/core/utils/fleet.FleetBuildRevision=$rev" -o "$stage/fleet-agent-linux-arm64" ./cmd/fleet-agent
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' -o "$stage/fleet-ca" ./cmd/fleet-ca
)
(
    cd "$root/agent"
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags '-s -w' -o "$stage/1panel-agent" ./cmd/server
    if [ -s "$root/agent/utils/vm/helper/bin/1panel-kvm-amd64" ]; then
        CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '-s -w' -o "$stage/1panel-agent-linux-amd64" ./cmd/server
    fi
    if [ -s "$root/agent/utils/vm/helper/bin/1panel-kvm-arm64" ]; then
        CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags '-s -w' -o "$stage/1panel-agent-linux-arm64" ./cmd/server
    fi
)
cp scripts/fleet-agent/*.sh scripts/fleet-agent/*.service scripts/fleet-agent/*.conf "$stage/"
cp docs/fleet/OFFLINE.md "$stage/README.md"
printf 'revision=%s\nplatform=linux/%s\nkvm_sha256=%s\n' "$rev" "$arch" "$expected" > "$stage/BUILD-INFO"
(
    cd "$stage"
    sha256sum 1panel-core 1panel-agent 1panel-agent-linux-* fleet-agent fleet-agent-linux-amd64 fleet-agent-linux-arm64 fleet-ca *.sh *.service *.conf README.md BUILD-INFO > SHA256SUMS
    tar -czf "$root/dist/1panel-fleet-linux-$arch-$rev.tar.gz" .
)
sha256sum "dist/1panel-fleet-linux-$arch-$rev.tar.gz" > "dist/1panel-fleet-linux-$arch-$rev.tar.gz.sha256"
