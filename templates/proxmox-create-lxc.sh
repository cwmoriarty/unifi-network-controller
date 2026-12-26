#!/bin/bash
set -euo pipefail

# Deploy UniFi Network __UNIFI_VERSION__ into an unprivileged Ubuntu 24.04 LXC on Proxmox VE.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UNIFI_DIR="${SCRIPT_DIR}/unifi"
ENTRYPOINT="${SCRIPT_DIR}/docker-entrypoint.sh"

CTID="${CTID:-$(pvesh get /cluster/nextid)}"
HOSTNAME="${HOSTNAME:-unifi-network}"
TEMPLATE_STORAGE="${TEMPLATE_STORAGE:-local}"
ROOTFS_STORAGE="${ROOTFS_STORAGE:-local-lvm}"
DISK_GB="${DISK_GB:-16}"
CORES="${CORES:-2}"
MEMORY_MB="${MEMORY_MB:-2048}"
BRIDGE="${BRIDGE:-vmbr0}"
IP_CONFIG="${IP_CONFIG:-dhcp}"

if ! command -v pct >/dev/null 2>&1; then
    echo "Error: 'pct' not found. Run this script on a Proxmox VE host." >&2
    exit 1
fi

if [ ! -d "$UNIFI_DIR" ]; then
    echo "Error: extracted UniFi directory not found at ${UNIFI_DIR}" >&2
    exit 1
fi

pveam update >/dev/null
UBUNTU_TMPL="$(pveam available --section system | awk '/ubuntu-24\.04-standard/ {print $2}' | sort -V | tail -1)"
if [ ! -f "/var/lib/vz/template/cache/${UBUNTU_TMPL}" ]; then
    pveam download "${TEMPLATE_STORAGE}" "${UBUNTU_TMPL}"
fi

pct create "${CTID}" "${TEMPLATE_STORAGE}:vztmpl/${UBUNTU_TMPL}" \
    --hostname "${HOSTNAME}" \
    --cores "${CORES}" \
    --memory "${MEMORY_MB}" \
    --swap 512 \
    --rootfs "${ROOTFS_STORAGE}:${DISK_GB}" \
    --net0 "name=eth0,bridge=${BRIDGE},ip=${IP_CONFIG}" \
    --unprivileged 1 \
    --onboot 1 \
    --start 1

pct push "${CTID}" "${ENTRYPOINT}" /usr/local/bin/unifi-network-run --perms 0755

pct exec "${CTID}" -- mkdir -p /usr/lib/unifi /usr/lib/unifi/data /usr/lib/unifi/logs /usr/lib/unifi/run
tar -cf - -C "${UNIFI_DIR}" . | pct exec "${CTID}" -- tar -xf - -C /usr/lib/unifi

pct exec "${CTID}" -- bash -euo pipefail -c "
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y --no-install-recommends ca-certificates curl gnupg binutils libcap2 postgresql
    curl -fsSL https://packages.adoptium.net/artifactory/api/gpg/key/public | gpg --dearmor -o /usr/share/keyrings/adoptium.gpg
    echo 'deb [signed-by=/usr/share/keyrings/adoptium.gpg] https://packages.adoptium.net/artifactory/deb noble main' > /etc/apt/sources.list.d/adoptium.list
    curl -fsSL https://www.mongodb.org/static/pgp/server-8.0.asc | gpg --dearmor -o /usr/share/keyrings/mongodb-server-8.0.gpg
    echo 'deb [signed-by=/usr/share/keyrings/mongodb-server-8.0.gpg] https://repo.mongodb.org/apt/ubuntu noble/mongodb-org/8.0 multiverse' > /etc/apt/sources.list.d/mongodb-org-8.0.list
    apt-get update
    apt-get install -y --no-install-recommends temurin-25-jre mongodb-org-server
    sed -i 's/^port = .*/port = 5434/' /etc/postgresql/*/main/postgresql.conf
    sed -i 's/scram-sha-256/trust/g; s/md5/trust/g' /etc/postgresql/*/main/pg_hba.conf
    systemctl restart postgresql
    su - postgres -c \"psql -p 5434 -c 'CREATE ROLE unifi_network_admin WITH SUPERUSER LOGIN;'\" || true
    su - postgres -c \"psql -p 5434 -c 'CREATE DATABASE unifi_network OWNER unifi_network_admin;'\" || true
    sed -i 's/port: 27017/port: 27117/' /etc/mongod.conf
    systemctl enable --now mongod
    printf '#!/bin/sh\nexit 0\n' > /usr/local/bin/sudo && chmod +x /usr/local/bin/sudo
    cat > /etc/systemd/system/unifi-network.service <<'EOF'
[Unit]
Description=UniFi Network Controller __UNIFI_VERSION__
After=network-online.target postgresql.service mongod.service
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=/usr/lib/unifi
Environment=UNIFI_DB_MODE=postgresql
ExecStart=/usr/local/bin/unifi-network-run
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    systemctl enable --now unifi-network.service
"

echo "UniFi Network __UNIFI_VERSION__ running in CT ${CTID} (HTTPS Web UI on port 8443)."
