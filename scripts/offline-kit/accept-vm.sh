#!/bin/sh
# Run inside a disposable, independently disconnected Linux guest.
set -eu
umask 077
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$#" -eq 4 ] || { echo "usage: accept-vm.sh --install|--verify KIT BASE_DIR PORT" >&2; exit 2; }
mode=$1
case "$mode" in --install|--verify) ;; *) exit 2;; esac
kit=$(cd "$2" && pwd -P)
base=$3
port=$4
[ "$(id -u)" -eq 0 ] || { echo "Run inside the acceptance VM as root" >&2; exit 1; }
case "$base" in /*) ;; *) exit 2;; esac
case "$port" in ''|0*|*[!0-9]*) exit 2;; esac
[ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || exit 2
phase=environment
result=failed
network=
keep_config=
boot_id=
media_sha=
report() {
    rc=$?
    trap - EXIT
    if [ -n "$network" ]; then docker_local network rm "$network" >/dev/null 2>&1 || rc=1; fi
    if [ -n "$keep_config" ]; then rm -f "$keep_config"; fi
    [ "$rc" -eq 0 ] || result=failed
    printf '{"result":"%s","phase":"%s","mode":"%s","bootId":"%s","mediaManifestSha256":"%s"}\n' \
        "$result" "$phase" "$mode" "$boot_id" "$media_sha"
    exit "$rc"
}
trap report EXIT
trap 'exit 1' HUP INT TERM
[ "$(cat /proc/1/comm)" = systemd ] &&
    ! systemd-detect-virt --container --quiet &&
    systemd-detect-virt --vm --quiet || {
        echo "A booted systemd VM is required; containers do not qualify" >&2
        exit 1
    }
routes4=$(ip -4 route show default)
routes6=$(ip -6 route show default)
[ -z "$routes4" ] && [ -z "$routes6" ] ||
    { echo "Disconnect networking and remove IPv4/IPv6 default routes before the test" >&2; exit 1; }
boot_id=$(cat /proc/sys/kernel/random/boot_id)
case "$boot_id" in ''|*[!0-9a-f-]*) boot_id=; exit 1;; esac
media_sha=$(sha256sum "$kit/SHA256SUMS" | cut -d ' ' -f1)
case "$media_sha" in ''|*[!0-9a-f]*) media_sha=; exit 1;; esac
# No default routes alone cannot rule out upstream routes or local proxies.
# The VM network must also be isolated at the hypervisor.
if [ "$mode" = --install ]; then
    phase=preflight
    sh "$kit/install.sh" --plan "$base" "$port" --with-docker >&2
    phase=install
    sh "$kit/install.sh" "$base" "$port" --with-docker >&2
fi
phase=services
for unit in 1panel-core.service 1panel-agent.service fleet-updater.timer; do
    systemctl is-active --quiet "$unit"
done
[ -S /etc/1panel/agent.sock ]
phase=https
curl --noproxy '*' --cacert "$base/1panel/secret/server.crt" --max-time 10     --silent --show-error --output /dev/null "https://127.0.0.1:$port/"
phase=docker
docker_local() {
    timeout 20 env -u DOCKER_CONTEXT -u DOCKER_HOST -u DOCKER_CONFIG HOME=/root         docker --host=unix:///var/run/docker.sock "$@"
}
docker_local info >/dev/null
network=$(docker_local network create --driver bridge "fleet-vm-smoke-$$")
phase=compose
docker_local compose version >&2
keep_config=$(mktemp /tmp/fleet-compose.XXXXXXXX)
printf 'services:\n  smoke:\n    image: busybox\n' > "$keep_config"
docker_local compose --project-name fleet-vm-smoke -f "$keep_config" config --quiet
phase=complete
result=passed
