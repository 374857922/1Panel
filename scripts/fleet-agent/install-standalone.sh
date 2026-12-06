#!/bin/sh
# Standalone offline installer for 1Panel Community + Fleet (Core or Agent).
# Works on BOTH fresh Linux servers (no official 1Panel installer required)
# and existing 1Panel v2 servers (preserves existing 1pctl, DBs and configs).
set -eu
umask 022

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/platform.sh"

ROLE=""
BASE_DIR="/opt"
PORT=""
USERNAME="admin"
PASSWORD=""
ENTRANCE=""
LANGUAGE="zh"
VERSION="v9.9.9"

usage() {
    cat <<'EOF'
Usage:
  sudo sh install-standalone.sh --role core  [--base-dir /opt] [--port 18080] [--username admin] [--password PASS] [--entrance PATH]
  sudo sh install-standalone.sh --role agent [--base-dir /opt]

Options:
  --role core|agent   Install as Fleet control plane (core) or managed node (agent)
  --base-dir DIR      1Panel data base directory for fresh installs (default: /opt)
  --port PORT         Web panel port for fresh core installs (default: random 10000-59999)
  --username USER     Initial admin username for fresh core installs (default: admin)
  --password PASS     Initial admin password for fresh core installs (default: random)
  --entrance PATH     Initial security entrance for fresh core installs (default: random)
  --language zh|en    Initial UI language (default: zh)
EOF
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --role) ROLE="${2:-}"; shift 2 ;;
        --base-dir) BASE_DIR="${2:-}"; shift 2 ;;
        --port) PORT="${2:-}"; shift 2 ;;
        --username) USERNAME="${2:-}"; shift 2 ;;
        --password) PASSWORD="${2:-}"; shift 2 ;;
        --entrance) ENTRANCE="${2:-}"; shift 2 ;;
        --language) LANGUAGE="${2:-}"; shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
    esac
done

case "$ROLE" in
    core|agent) ;;
    *) echo "Error: --role must be 'core' or 'agent'." >&2; usage >&2; exit 2 ;;
esac

if [ "$(id -u)" -ne 0 ]; then
    echo "Error: please run as root (sudo)." >&2
    exit 1
fi

fleet_require_systemd
fleet_require_tools install systemctl sha256sum tr head od

cd "$SCRIPT_DIR"
if [ -f SHA256SUMS ]; then
    echo "[1/5] Verifying offline package checksums..."
    sha256sum -c SHA256SUMS
fi

case "$(uname -m)" in
    x86_64|amd64) HOST_ARCH="amd64" ;;
    aarch64|arm64) HOST_ARCH="arm64" ;;
    *) echo "Error: unsupported CPU architecture: $(uname -m)" >&2; exit 1 ;;
esac

resolve_bin() {
    name=$1
    if [ -f "$SCRIPT_DIR/$name-linux-$HOST_ARCH" ]; then
        printf '%s\n' "$SCRIPT_DIR/$name-linux-$HOST_ARCH"
    elif [ -f "$SCRIPT_DIR/$name" ]; then
        printf '%s\n' "$SCRIPT_DIR/$name"
    else
        echo "Missing binary for $HOST_ARCH: $name" >&2
        exit 1
    fi
}

CORE_BIN=$(resolve_bin 1panel-core)
AGENT_BIN=$(resolve_bin 1panel-agent)
FLEET_AGENT_BIN=$(resolve_bin fleet-agent)
FLEET_CA_BIN=$(resolve_bin fleet-ca)

for bin_path in "$CORE_BIN" "$AGENT_BIN" "$FLEET_AGENT_BIN" "$FLEET_CA_BIN"; do
    fleet_check_binary "$bin_path"
done

rand_alnum() {
    len=$1
    tr -dc 'A-Za-z0-9' < /dev/urandom | head -c "$len"
}

rand_port() {
    n=$(od -An -tu2 -N2 /dev/urandom | tr -d ' ')
    echo $(( (n % 45000) + 12000 ))
}

generate_1pctl() {
    [ -n "$PORT" ] || PORT=$(rand_port)
    [ -n "$PASSWORD" ] || PASSWORD=$(rand_alnum 14)
    [ -n "$ENTRANCE" ] || ENTRANCE=$(rand_alnum 8)

    mkdir -p "$BASE_DIR/1panel/db" "$BASE_DIR/1panel/log" "$BASE_DIR/1panel/conf" \
             "$BASE_DIR/1panel/tmp" "$BASE_DIR/1panel/backup" "$BASE_DIR/1panel/apps" \
             "$BASE_DIR/1panel/www" /etc/1panel

    cat > /usr/local/bin/1pctl <<EOF
#!/bin/sh
# 1Panel standalone control script
BASE_DIR=$BASE_DIR
ORIGINAL_PORT=$PORT
ORIGINAL_VERSION=$VERSION
ORIGINAL_USERNAME=$USERNAME
ORIGINAL_PASSWORD=$PASSWORD
ORIGINAL_ENTRANCE=$ENTRANCE
LANGUAGE=$LANGUAGE
PANEL_EDITION=cn

case "\${1:-}" in
    status)
        systemctl status 1panel-core.service 1panel-agent.service --no-pager
        ;;
    start)
        systemctl start 1panel-agent.service 1panel-core.service
        ;;
    stop)
        systemctl stop 1panel-core.service 1panel-agent.service
        ;;
    restart)
        systemctl restart 1panel-agent.service 1panel-core.service
        ;;
    user-info)
        /usr/local/bin/1panel-core user-info
        ;;
    version)
        echo "\$ORIGINAL_VERSION"
        ;;
    *)
        echo "Usage: 1pctl {status|start|stop|restart|user-info|version}"
        exit 1
        ;;
esac
EOF
    chmod 0755 /usr/local/bin/1pctl
}

FRESH_INSTALL=0
if [ ! -f /usr/local/bin/1pctl ]; then
    FRESH_INSTALL=1
    echo "[2/5] Fresh server detected: initializing /usr/local/bin/1pctl and $BASE_DIR/1panel..."
    generate_1pctl
else
    echo "[2/5] Existing 1Panel detected: preserving /usr/local/bin/1pctl and databases..."
    sed -i "s/^ORIGINAL_VERSION=.*/ORIGINAL_VERSION=$VERSION/" /usr/local/bin/1pctl 2>/dev/null || true
    if command -v python3 >/dev/null 2>&1; then
        for dbfile in "$BASE_DIR/1panel/db/core.db" "$BASE_DIR/1panel/db/agent.db"; do
            if [ -f "$dbfile" ]; then
                python3 -c "import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.execute(\"UPDATE settings SET value=? WHERE key='SystemVersion'\", (sys.argv[2],)); c.commit()" "$dbfile" "$VERSION" 2>/dev/null || true
            fi
        done
    fi
fi

echo "[3/5] Installing binaries and systemd units..."
systemctl stop 1panel-core.service 2>/dev/null || true
systemctl stop 1panel-agent.service 2>/dev/null || true

[ -f /usr/local/bin/1panel-core ] && cp -f /usr/local/bin/1panel-core /usr/local/bin/1panel-core.bak || true
[ -f /usr/local/bin/1panel-agent ] && cp -f /usr/local/bin/1panel-agent /usr/local/bin/1panel-agent.bak || true

install -o root -g root -m 0755 "$CORE_BIN" /usr/local/bin/1panel-core
install -o root -g root -m 0755 "$AGENT_BIN" /usr/local/bin/1panel-agent
install -o root -g root -m 0755 "$FLEET_CA_BIN" /usr/local/sbin/fleet-ca
install -o root -g root -m 0755 "$FLEET_AGENT_BIN" /usr/local/sbin/fleet-agent

if [ ! -f /etc/systemd/system/1panel-agent.service ]; then
    install -o root -g root -m 0644 "$SCRIPT_DIR/1panel-agent.service" /etc/systemd/system/1panel-agent.service
fi
if [ ! -f /etc/systemd/system/1panel-core.service ]; then
    install -o root -g root -m 0644 "$SCRIPT_DIR/1panel-core.service" /etc/systemd/system/1panel-core.service
fi
systemctl daemon-reload

if [ "$ROLE" = "core" ]; then
    mkdir -p /etc/1panel/fleet-binaries
    for agent_bin in fleet-agent-linux-amd64 fleet-agent-linux-arm64 1panel-agent-linux-amd64 1panel-agent-linux-arm64; do
        if [ -f "$SCRIPT_DIR/$agent_bin" ]; then
            install -o root -g root -m 0755 "$SCRIPT_DIR/$agent_bin" "/etc/1panel/fleet-binaries/$agent_bin"
        fi
    done

    echo "[4/5] Configuring Fleet CA and Core environment..."
    CA_DIR="/etc/1panel/fleet-ca"
    CP_FILE="$CA_DIR/control-plane-id"
    mkdir -p "$CA_DIR"
    chmod 0700 "$CA_DIR"
    if [ -f "$CP_FILE" ]; then
        CP_ID=$(cat "$CP_FILE")
    else
        CP_ID=$(cat /proc/sys/kernel/random/uuid)
        printf '%s\n' "$CP_ID" > "$CP_FILE"
        chmod 0600 "$CP_FILE"
    fi
    if [ ! -f "$CA_DIR/ca.pem" ]; then
        /usr/local/sbin/fleet-ca -dir "$CA_DIR" -control-plane-id "$CP_ID" init
    fi
    /usr/local/sbin/fleet-ca -dir "$CA_DIR" -control-plane-id "$CP_ID" check

    mkdir -p /etc/systemd/system/1panel-core.service.d
    cat > /etc/systemd/system/1panel-core.service.d/fleet.conf <<EOF
[Service]
Environment="PANEL_FLEET_CA_DIR=$CA_DIR"
Environment="PANEL_FLEET_CONTROL_PLANE_ID=$CP_ID"
Environment="PANEL_FLEET_MONITOR=true"
EOF
    systemctl daemon-reload

    echo "[5/5] Enabling and starting 1panel-agent and 1panel-core..."
    systemctl enable --now 1panel-agent.service
    systemctl enable --now 1panel-core.service

    echo ""
    echo "============================================================"
    echo " 1Panel Fleet Core installation complete!"
    echo " Control Plane ID : $CP_ID"
    echo " Fleet CA Dir     : $CA_DIR (back up this directory safely!)"
    if [ "$FRESH_INSTALL" -eq 1 ]; then
        echo " Panel Port       : $PORT"
        echo " Entrance         : /$ENTRANCE"
        echo " Username         : $USERNAME"
        echo " Password         : $PASSWORD"
    else
        echo " Existing 1Panel login info preserved (run: 1pctl user-info)"
    fi
    echo ""
    echo " IMPORTANT: Open 1Panel -> Settings -> Security -> Panel SSL"
    echo " and enable HTTPS (self-signed cert works) before using Fleet."
    echo "============================================================"
else
    echo "[4/5] Starting local 1panel-agent and waiting for /etc/1panel/agent.sock..."
    systemctl enable --now 1panel-agent.service
    i=0
    while [ ! -S /etc/1panel/agent.sock ] && [ "$i" -lt 20 ]; do
        sleep 1
        i=$((i + 1))
    done
    if [ ! -S /etc/1panel/agent.sock ]; then
        echo "Error: /etc/1panel/agent.sock did not appear; inspect: journalctl -u 1panel-agent.service" >&2
        exit 1
    fi

    echo "[5/5] Running Fleet preflight and bootstrapping target node identity..."
    sh "$SCRIPT_DIR/preflight.sh" "$FLEET_AGENT_BIN"
    sh "$SCRIPT_DIR/bootstrap.sh" "$FLEET_AGENT_BIN"
    echo ""
    echo "============================================================"
    echo " Target node bootstrapped!"
    echo " Next steps:"
    echo " 1. Copy the 'csr' value above into Core -> Fleet Management."
    echo " 2. Approve CSR, issue certificate, and export fleet-pairing.json."
    echo " 3. Upload fleet-pairing.json here and run:"
    echo "    sudo sh $SCRIPT_DIR/install.sh ./fleet-pairing.json <64-CHAR-CA-SHA256>"
    echo "============================================================"
fi
