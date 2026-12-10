#!/bin/sh
# Connected build only. The fixed digests are reviewed together with the versions.
set -eu
out=$1
arch=$2
engine=29.10.1
compose=v5.8.1
case "$arch" in
  amd64)
    upstream=x86_64
    engine_sha=061642059fa7f2ed9b2f04a327a951cff4249585cf04b2661c2a6539197c9962
    compose_sha=cf2713394ca63900da5d00e0be12045634cea93a504e1ab2f2ae24eed7f2d359
    ;;
  arm64)
    upstream=aarch64
    engine_sha=a38c8a9ef6d17bce07499bfd3a3688542274769dc3b4f75c06ea2705fe65053e
    compose_sha=e169103deb35aa6633a78eca0a2a0658275d573dd689a33c839c71badfa00cce
    ;;
  *) echo "Unsupported Docker architecture: $arch" >&2; exit 2 ;;
esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM
curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 "https://download.docker.com/linux/static/stable/$upstream/docker-$engine.tgz" -o "$work/engine.tgz"
curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 "https://github.com/docker/compose/releases/download/$compose/docker-compose-linux-$upstream" -o "$work/compose"
printf '%s  %s\n' "$engine_sha" "$work/engine.tgz" "$compose_sha" "$work/compose" | sha256sum -c -
mkdir "$out/docker"
for bin in docker dockerd containerd containerd-shim-runc-v2 ctr runc docker-init docker-proxy; do
    tar -xOzf "$work/engine.tgz" "docker/$bin" > "$out/docker/$bin"
    chmod 755 "$out/docker/$bin"
done
install -m 755 "$work/compose" "$out/docker/docker-compose"
printf '%s\n' "$arch" > "$out/docker/ARCH"
