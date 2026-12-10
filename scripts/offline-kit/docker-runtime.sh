#!/bin/sh
# Only call from the verified offline media on a systemd host.
set -eu
umask 077
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
kit=$(cd "$(dirname "$0")" && pwd -P)
payload=$kit/docker
runtime=/usr/local/lib/1panel-fleet-docker
plugins=/usr/local/lib/docker/cli-plugins
unit=/etc/systemd/system/docker.service
die() { echo "ERROR: $*" >&2; exit 1; }
absent() { [ ! -e "$1" ] && [ ! -L "$1" ]; }
local_docker() { timeout 5 env -u DOCKER_CONTEXT -u DOCKER_HOST -u DOCKER_CONFIG HOME=/root docker --host=unix:///var/run/docker.sock "$@"; }

verify_payload() {
    case "$(uname -m)" in
      x86_64) arch=amd64 ;;
      aarch64) arch=arm64 ;;
      *) die "Unsupported Docker architecture" ;;
    esac
    [ "$(cat "$payload/ARCH")" = "$arch" ] || die "Wrong Docker payload architecture"
    for bin in docker dockerd containerd containerd-shim-runc-v2 ctr runc docker-init docker-proxy docker-compose; do
        [ -f "$payload/$bin" ] && [ -x "$payload/$bin" ] || die "Missing Docker payload: $bin"
    done
    "$payload/docker" --version || die "Cannot run the bundled Docker CLI"
    "$payload/docker-compose" version || die "Cannot run the bundled Compose plugin"
}
ready() {
    command -v docker >/dev/null 2>&1 &&
        local_docker info >/dev/null 2>&1 &&
        local_docker compose version >/dev/null 2>&1
}

install_kind() {
    if ready; then echo reuse; return; fi
    verify_payload >&2
    if command -v docker >/dev/null 2>&1; then
        local_docker info >/dev/null 2>&1 || die "Existing Docker is not ready; start or repair it before continuing"
        for dir in /root/.docker/cli-plugins "$plugins" /usr/local/libexec/docker/cli-plugins /usr/lib/docker/cli-plugins /usr/libexec/docker/cli-plugins; do
            absent "$dir/docker-compose" || die "Existing Compose plugin requires manual repair"
        done
        echo compose-only
        return
    fi
    for bin in dockerd containerd runc; do
        if command -v "$bin" >/dev/null 2>&1; then die "Existing $bin installation requires manual review"; fi
    done
    for path in "$runtime" "$plugins/docker-compose" "$unit" /usr/local/bin/docker /etc/docker /var/lib/docker /var/lib/containerd /run/docker.sock; do
        absent "$path" || die "Existing Docker state: $path"
    done
    for name in docker.service docker.socket containerd.service; do
        [ "$(systemctl show "$name" -p LoadState --value || true)" = not-found ] ||
            die "Existing or unreadable systemd unit: $name"
    done
    echo fresh
}

case "${1:-}" in
    --check) ready || die "A running local Docker Engine and Docker Compose are required" ;;
    --verify) verify_payload ;;
    --plan) install_kind ;;
    --install)
        [ "$(id -u)" -eq 0 ] || die "Docker installation requires root"
        kind=$(install_kind) || exit 1
        case "$kind" in reuse) exit 0;; esac
        if [ "$kind" = compose-only ]; then
            install -d -m 755 "$plugins"
            tmp=$(mktemp "$plugins/.fleet-compose.XXXXXXXX")
            trap 'rm -f "$tmp"' EXIT HUP INT TERM
            install -m 755 "$payload/docker-compose" "$tmp"
            ln "$tmp" "$plugins/docker-compose"
            if ! ready; then
                if [ "$tmp" -ef "$plugins/docker-compose" ]; then rm "$plugins/docker-compose"; fi
                die "Docker Compose plugin did not load"
            fi
            exit 0
        fi
        command -v iptables >/dev/null || die "iptables is required for a fresh Docker Engine"
        install -d -m 755 "$plugins"
        mkdir -m 755 "$runtime"
        for bin in docker dockerd containerd containerd-shim-runc-v2 ctr runc docker-init docker-proxy docker-compose; do
            install -m 755 "$payload/$bin" "$runtime/$bin"
        done
        ln -s "$runtime/docker" /usr/local/bin/docker
        ln -s "$runtime/docker-compose" "$plugins/docker-compose"
        # Exclusive creation preserves units installed by an administrator.
        (
            set -C
            umask 022
            cat > "$unit" <<'UNIT'
[Unit]
Description=Docker Engine installed from the 1Panel offline kit
After=network-online.target
Wants=network-online.target

[Service]
Type=notify
Environment=PATH=/usr/local/lib/1panel-fleet-docker:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ExecStart=/usr/local/lib/1panel-fleet-docker/dockerd --host=unix:///var/run/docker.sock
Delegate=yes
KillMode=process
Restart=on-failure

[Install]
WantedBy=multi-user.target
UNIT
        )
        systemctl daemon-reload
        systemctl start docker.service
        ready || die "Docker did not become ready; inspect journalctl -u docker.service"
        systemctl enable docker.service
        ;;
    *) die "usage: docker-runtime.sh --check|--verify|--plan|--install" ;;
esac
