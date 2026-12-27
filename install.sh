#!/usr/bin/env bash
set -euo pipefail

# One-command installer for standalone UniFi Network Controller 11.x on Debian / Ubuntu.
# Adds Adoptium (Java 25), MongoDB 8.0, and the GPG-signed unifi-network-controller APT repo.

if [[ "${EUID}" -ne 0 ]]; then
    echo "Error: run this script as root (e.g. curl -fsSL ... | sudo bash)" >&2
    exit 1
fi

if [[ ! -f /etc/os-release ]]; then
    echo "Error: /etc/os-release not found; Debian or Ubuntu is required." >&2
    exit 1
fi

# shellcheck disable=SC1091
source /etc/os-release
OS_ID="${ID:-}"
CODENAME="${VERSION_CODENAME:-}"

if [[ "$OS_ID" != "debian" && "$OS_ID" != "ubuntu" ]]; then
    echo "Error: unsupported OS '${OS_ID}'. Expected debian or ubuntu." >&2
    exit 1
fi

ARCH="$(dpkg --print-architecture)"
if [[ "$ARCH" != "amd64" && "$ARCH" != "arm64" ]]; then
    echo "Error: unsupported architecture '${ARCH}'. Expected amd64 or arm64." >&2
    exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl gnupg

mkdir -p /usr/share/keyrings

# 1. Adoptium Temurin 25 JRE
ADOPTIUM_CODENAME="$CODENAME"
if [[ "$OS_ID" == "debian" && "$CODENAME" == "trixie" ]]; then
    ADOPTIUM_CODENAME="bookworm"
fi
curl -fsSL https://packages.adoptium.net/artifactory/api/gpg/key/public \
    | gpg --dearmor --yes -o /usr/share/keyrings/adoptium.gpg
echo "deb [arch=${ARCH} signed-by=/usr/share/keyrings/adoptium.gpg] https://packages.adoptium.net/artifactory/deb ${ADOPTIUM_CODENAME} main" \
    > /etc/apt/sources.list.d/adoptium.list

# 2. MongoDB 8.0
MONGO_CODENAME="$CODENAME"
MONGO_COMP="multiverse"
if [[ "$OS_ID" == "debian" ]]; then
    MONGO_COMP="main"
    if [[ "$CODENAME" == "trixie" ]]; then
        MONGO_CODENAME="bookworm"
    fi
fi
curl -fsSL https://www.mongodb.org/static/pgp/server-8.0.asc \
    | gpg --dearmor --yes -o /usr/share/keyrings/mongodb-server-8.0.gpg
echo "deb [arch=${ARCH} signed-by=/usr/share/keyrings/mongodb-server-8.0.gpg] https://repo.mongodb.org/apt/${OS_ID} ${MONGO_CODENAME}/mongodb-org/8.0 ${MONGO_COMP}" \
    > /etc/apt/sources.list.d/mongodb-org-8.0.list

# 3. GPG-signed unifi-network-controller APT repo
curl -fsSL https://cwmoriarty.com/unifi-network-controller/apt/unifi-network-controller.gpg \
    -o /usr/share/keyrings/unifi-network-controller.gpg
chmod 0644 /usr/share/keyrings/unifi-network-controller.gpg
echo "deb [arch=${ARCH} signed-by=/usr/share/keyrings/unifi-network-controller.gpg] https://cwmoriarty.com/unifi-network-controller/apt ./" \
    > /etc/apt/sources.list.d/unifi-network-controller.list

apt-get update
apt-get install -y --no-install-recommends postgresql temurin-25-jre mongodb-org-server unifi-network-controller

echo ""
echo "UniFi Network Controller installed."
echo "Web UI: https://$(hostname -I | awk '{print $1}'):8443"
echo "Status: systemctl status unifi-network.service"
