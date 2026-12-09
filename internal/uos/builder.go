package uos

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type BuildOptions struct {
	ImageRepo          string
	UOSVersionOverride string
	DockerBuildRuntime string // "", "docker", or "podman"
}

type BuildResult struct {
	Info                     NetworkInfo
	PayloadTarGz             string
	DockerfilePath           string
	EntrypointPath           string
	ComposePath              string
	ExternalMongoComposePath string
	ProxmoxScriptPath        string
}

func isPostgresNetworkVersion(netVer string) bool {
	majorStr, _, _ := strings.Cut(strings.TrimPrefix(netVer, "v"), ".")
	major, err := strconv.Atoi(majorStr)
	return err == nil && major >= 11
}

const entrypointSH = `#!/bin/bash
set -euo pipefail

BASE_DIR="${UNIFI_BASE_DIR:-/usr/lib/unifi}"
DATA_DIR="${BASE_DIR}/data"
LOG_DIR="${BASE_DIR}/logs"
RUN_DIR="${BASE_DIR}/run"
PROPS_FILE="${DATA_DIR}/system.properties"
DB_MODE="${UNIFI_DB_MODE:-postgresql}"

mkdir -p "$DATA_DIR" "$LOG_DIR" "$RUN_DIR"
cd "$BASE_DIR"

set_prop() {
    local key="$1"
    local val="$2"
    if [ ! -f "$PROPS_FILE" ]; then
        printf '%s=%s\n' "$key" "$val" > "$PROPS_FILE"
        return
    fi
    local tmp_file="${PROPS_FILE}.tmp.$$"
    awk -v k="$key" -v v="$val" '
        BEGIN { updated = 0 }
        index($0, k "=") == 1 { print k "=" v; updated = 1; next }
        { print }
        END { if (!updated) print k "=" v }
    ' "$PROPS_FILE" > "$tmp_file"
    mv "$tmp_file" "$PROPS_FILE"
}

if [ -n "${UNIFI_SYSTEM_IP:-}" ]; then
    set_prop "system_ip" "$UNIFI_SYSTEM_IP"
fi

if [ "$DB_MODE" = "mongodb" ] && [ -n "${MONGO_HOST:-}" ]; then
    MONGO_PORT="${MONGO_PORT:-27017}"
    MONGO_DBNAME="${MONGO_DBNAME:-unifi}"
    MONGO_AUTHSOURCE="${MONGO_AUTHSOURCE:-admin}"
    MONGO_AUTH=""
    if [ -n "${MONGO_USER:-}" ] && [ -n "${MONGO_PASS:-}" ]; then
        MONGO_AUTH="${MONGO_USER}:${MONGO_PASS}@"
    fi
    BASE_URI="mongodb://${MONGO_AUTH}${MONGO_HOST}:${MONGO_PORT}/${MONGO_DBNAME}?authSource=${MONGO_AUTHSOURCE}"
    STAT_URI="mongodb://${MONGO_AUTH}${MONGO_HOST}:${MONGO_PORT}/${MONGO_DBNAME}_stat?authSource=${MONGO_AUTHSOURCE}"
    set_prop "db.mongo.local" "false"
    set_prop "db.mongo.uri" "$BASE_URI"
    set_prop "statdb.mongo.uri" "$STAT_URI"
    set_prop "unifi.db.name" "$MONGO_DBNAME"
fi

JVM_OPTS=(
    "-Dfile.encoding=UTF-8"
    "-Djava.awt.headless=true"
    "-Dapple.awt.UIElement=true"
    "-Dunifi.core.enabled=${UNIFI_CORE_ENABLED:-false}"
    "-Dunifi.mongodb.service.enabled=false"
    "-Dunifi.rmq.enabled=false"
    "-Dunifi.datadir=${DATA_DIR}"
    "-Dunifi.logdir=${LOG_DIR}"
    "-Dunifi.rundir=${RUN_DIR}"
    "-XX:+UseParallelGC"
    "-XX:+ExitOnOutOfMemoryError"
    "--add-opens" "java.base/java.lang=ALL-UNNAMED"
    "--add-opens" "java.base/java.time=ALL-UNNAMED"
    "--add-opens" "java.base/sun.security.util=ALL-UNNAMED"
    "--add-opens" "java.base/java.io=ALL-UNNAMED"
    "--add-opens" "java.rmi/sun.rmi.transport=ALL-UNNAMED"
)

if [ "$DB_MODE" = "postgresql" ]; then
    JVM_OPTS+=("-Dunifi.active.db.mode=postgresql")
fi
if [ -n "${JVM_INIT_HEAP_SIZE:-}" ]; then
    JVM_OPTS+=("-Xms${JVM_INIT_HEAP_SIZE}")
fi
if [ -n "${JVM_MAX_HEAP_SIZE:-1024M}" ]; then
    JVM_OPTS+=("-Xmx${JVM_MAX_HEAP_SIZE:-1024M}")
fi
if [ -n "${JVM_EXTRA_OPTS:-}" ]; then
    # shellcheck disable=SC2206
    JVM_OPTS+=(${JVM_EXTRA_OPTS})
fi

if [ "$DB_MODE" = "postgresql" ]; then
    exec java "${JVM_OPTS[@]}" -jar "${BASE_DIR}/lib/ace.jar"
fi
exec java "${JVM_OPTS[@]}" -jar "${BASE_DIR}/lib/ace.jar" start
`

func renderDockerfile(info NetworkInfo, payloadName string) string {
	if isPostgresNetworkVersion(info.NetworkVersion) {
		return fmt.Sprintf(`FROM eclipse-temurin:%d-jre-noble

LABEL org.opencontainers.image.title="UniFi Network Controller %s (extracted from %s)" \
      org.opencontainers.image.version="%s"

ENV DEBIAN_FRONTEND=noninteractive \
    TZ=UTC \
    JVM_INIT_HEAP_SIZE=512M \
    JVM_MAX_HEAP_SIZE=1024M \
    UNIFI_BASE_DIR=/usr/lib/unifi \
    UNIFI_DB_MODE=postgresql

RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        binutils \
        libcap2 \
        logrotate \
        tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && printf '#!/bin/sh\nexit 0\n' > /usr/local/bin/sudo \
    && chmod +x /usr/local/bin/sudo

COPY %s /tmp/unifi-network.tar.gz
RUN tar -xzf /tmp/unifi-network.tar.gz -C / \
    && rm -f /tmp/unifi-network.tar.gz \
    && mkdir -p /usr/lib/unifi/data /usr/lib/unifi/logs /usr/lib/unifi/run

COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod +x /usr/local/bin/docker-entrypoint.sh

WORKDIR /usr/lib/unifi
VOLUME ["/usr/lib/unifi/data", "/usr/lib/unifi/logs"]

EXPOSE 8443/tcp 8080/tcp 8843/tcp 8880/tcp 6789/tcp 3478/udp 10001/udp 5514/udp

HEALTHCHECK --interval=60s --timeout=5s --start-period=60s --retries=3 \
    CMD curl -kfsS https://127.0.0.1:8443/status >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
`, info.JavaMajor, info.NetworkVersion, info.UOSVersion, info.NetworkVersion, payloadName)
	}

	return fmt.Sprintf(`FROM eclipse-temurin:%d-jre-noble

ARG INSTALL_EMBEDDED_MONGO=true

LABEL org.opencontainers.image.title="UniFi Network Controller %s (extracted from %s)" \
      org.opencontainers.image.version="%s"

ENV DEBIAN_FRONTEND=noninteractive \
    TZ=UTC \
    JVM_INIT_HEAP_SIZE=512M \
    JVM_MAX_HEAP_SIZE=1024M \
    UNIFI_BASE_DIR=/usr/lib/unifi \
    UNIFI_DB_MODE=mongodb

RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        gnupg \
        binutils \
        libcap2 \
        logrotate \
        tzdata \
    && if [ "${INSTALL_EMBEDDED_MONGO}" = "true" ]; then \
        curl -fsSL https://www.mongodb.org/static/pgp/server-8.0.asc \
            | gpg --dearmor -o /usr/share/keyrings/mongodb-server-8.0.gpg \
        && echo "deb [ signed-by=/usr/share/keyrings/mongodb-server-8.0.gpg ] https://repo.mongodb.org/apt/ubuntu noble/mongodb-org/8.0 multiverse" \
            > /etc/apt/sources.list.d/mongodb-org-8.0.list \
        && apt-get update \
        && apt-get install -y --no-install-recommends mongodb-org-server; \
    fi \
    && rm -rf /var/lib/apt/lists/*

COPY %s /tmp/unifi-network.tar.gz
RUN tar -xzf /tmp/unifi-network.tar.gz -C / \
    && rm -f /tmp/unifi-network.tar.gz \
    && mkdir -p /usr/lib/unifi/data /usr/lib/unifi/logs /usr/lib/unifi/run

COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod +x /usr/local/bin/docker-entrypoint.sh

WORKDIR /usr/lib/unifi
VOLUME ["/usr/lib/unifi/data", "/usr/lib/unifi/logs"]

EXPOSE 8443/tcp 8080/tcp 8843/tcp 8880/tcp 6789/tcp 3478/udp 10001/udp 5514/udp

HEALTHCHECK --interval=60s --timeout=5s --start-period=60s --retries=3 \
    CMD curl -kfsS https://127.0.0.1:8443/status >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
`, info.JavaMajor, info.NetworkVersion, info.UOSVersion, info.NetworkVersion, payloadName)
}

func renderCompose(repo, netVer string) string {
	if isPostgresNetworkVersion(netVer) {
		return fmt.Sprintf(`services:
  unifi-db:
    image: postgres:14
    container_name: unifi-db
    restart: unless-stopped
    command: ["postgres", "-c", "port=5434"]
    environment:
      - POSTGRES_HOST_AUTH_METHOD=trust
      - POSTGRES_USER=unifi_network_admin
      - POSTGRES_DB=unifi_network
    volumes:
      - ./pg-data:/var/lib/postgresql/data
    ports:
      - "8443:8443"     # UniFi Network Web UI (HTTPS)
      - "8080:8080"     # Device inform
      - "3478:3478/udp" # STUN
      - "10001:10001/udp" # AP discovery
      - "8843:8843"     # HTTPS guest portal
      - "8880:8880"     # HTTP guest portal
      - "6789:6789"     # Mobile speed test
      - "5514:5514/udp" # Remote syslog
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -p 5434 -U unifi_network_admin -d unifi_network"]
      interval: 5s
      timeout: 5s
      retries: 10

  unifi-mongo:
    image: mongo:8.0
    container_name: unifi-mongo
    network_mode: "service:unifi-db"
    depends_on:
      unifi-db:
        condition: service_healthy
    restart: unless-stopped
    command: ["mongod", "--port", "27117", "--bind_ip", "127.0.0.1"]
    volumes:
      - ./mongo-data:/data/db

  unifi-network:
    build:
      context: .
      dockerfile: Dockerfile
    image: %s:%s
    container_name: unifi-network
    network_mode: "service:unifi-db"
    depends_on:
      unifi-db:
        condition: service_healthy
      unifi-mongo:
        condition: service_started
    restart: unless-stopped
    environment:
      - TZ=America/New_York
      - JVM_INIT_HEAP_SIZE=512M
      - JVM_MAX_HEAP_SIZE=1024M
      - UNIFI_DB_MODE=postgresql
      # - UNIFI_SYSTEM_IP=192.168.1.10
    volumes:
      - ./unifi-data:/usr/lib/unifi/data
      - ./unifi-logs:/usr/lib/unifi/logs
`, repo, netVer)
	}

	return fmt.Sprintf(`services:
  unifi-network:
    build:
      context: .
      dockerfile: Dockerfile
    image: %s:%s
    container_name: unifi-network
    restart: unless-stopped
    environment:
      - TZ=America/New_York
      - JVM_INIT_HEAP_SIZE=512M
      - JVM_MAX_HEAP_SIZE=1024M
      - UNIFI_DB_MODE=mongodb
      # - UNIFI_SYSTEM_IP=192.168.1.10
    volumes:
      - ./unifi-data:/usr/lib/unifi/data
      - ./unifi-logs:/usr/lib/unifi/logs
    ports:
      - "8443:8443"     # UniFi Network Web UI (HTTPS)
      - "8080:8080"     # Device inform
      - "3478:3478/udp" # STUN
      - "10001:10001/udp" # AP discovery
      - "8843:8843"     # HTTPS guest portal
      - "8880:8880"     # HTTP guest portal
      - "6789:6789"     # Mobile speed test
      - "5514:5514/udp" # Remote syslog
`, repo, netVer)
}

func renderExternalMongoCompose(repo, netVer string) string {
	return fmt.Sprintf(`services:
  unifi-db:
    image: mongo:8.0
    container_name: unifi-db
    restart: unless-stopped
    environment:
      - MONGO_INITDB_ROOT_USERNAME=unifi
      - MONGO_INITDB_ROOT_PASSWORD=change-me
    volumes:
      - ./mongo-data:/data/db

  unifi-network:
    build:
      context: .
      dockerfile: Dockerfile
      args:
        INSTALL_EMBEDDED_MONGO: "false"
    image: %s:%s-slim
    container_name: unifi-network
    depends_on:
      - unifi-db
    restart: unless-stopped
    environment:
      - TZ=America/New_York
      - JVM_INIT_HEAP_SIZE=512M
      - JVM_MAX_HEAP_SIZE=1024M
      - UNIFI_DB_MODE=mongodb
      - MONGO_HOST=unifi-db
      - MONGO_PORT=27017
      - MONGO_DBNAME=unifi
      - MONGO_USER=unifi
      - MONGO_PASS=change-me
      - MONGO_AUTHSOURCE=admin
    volumes:
      - ./unifi-data:/usr/lib/unifi/data
      - ./unifi-logs:/usr/lib/unifi/logs
    ports:
      - "8443:8443"
      - "8080:8080"
      - "3478:3478/udp"
      - "10001:10001/udp"
      - "8843:8843"
      - "8880:8880"
      - "6789:6789"
      - "5514:5514/udp"
`, repo, netVer)
}

func renderProxmoxScript(info NetworkInfo, payloadName string) string {
	return fmt.Sprintf(`#!/bin/bash
set -euo pipefail

# Deploy UniFi Network %s (extracted from %s)
# into an unprivileged Ubuntu 24.04 LXC on Proxmox VE (no Podman, no UniFi OS).

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PAYLOAD="${SCRIPT_DIR}/%s"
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

pct push "${CTID}" "${PAYLOAD}" /tmp/unifi-network.tar.gz
pct push "${CTID}" "${ENTRYPOINT}" /usr/local/bin/unifi-network-run --perms 0755

pct exec "${CTID}" -- bash -euo pipefail -c "
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y --no-install-recommends ca-certificates curl gnupg binutils libcap2 postgresql
    curl -fsSL https://packages.adoptium.net/artifactory/api/gpg/key/public | gpg --dearmor -o /usr/share/keyrings/adoptium.gpg
    echo 'deb [signed-by=/usr/share/keyrings/adoptium.gpg] https://packages.adoptium.net/artifactory/deb noble main' > /etc/apt/sources.list.d/adoptium.list
    curl -fsSL https://www.mongodb.org/static/pgp/server-8.0.asc | gpg --dearmor -o /usr/share/keyrings/mongodb-server-8.0.gpg
    echo 'deb [signed-by=/usr/share/keyrings/mongodb-server-8.0.gpg] https://repo.mongodb.org/apt/ubuntu noble/mongodb-org/8.0 multiverse' > /etc/apt/sources.list.d/mongodb-org-8.0.list
    apt-get update
    apt-get install -y --no-install-recommends temurin-%d-jre mongodb-org-server
    sed -i 's/^port = .*/port = 5434/' /etc/postgresql/*/main/postgresql.conf
    sed -i 's/scram-sha-256/trust/g; s/md5/trust/g' /etc/postgresql/*/main/pg_hba.conf
    systemctl restart postgresql
    su - postgres -c \"psql -p 5434 -c 'CREATE ROLE unifi_network_admin WITH SUPERUSER LOGIN;'\" || true
    su - postgres -c \"psql -p 5434 -c 'CREATE DATABASE unifi_network OWNER unifi_network_admin;'\" || true
    sed -i 's/port: 27017/port: 27117/' /etc/mongod.conf
    systemctl enable --now mongod
    printf '#!/bin/sh\nexit 0\n' > /usr/local/bin/sudo && chmod +x /usr/local/bin/sudo
    tar -xzf /tmp/unifi-network.tar.gz -C /
    rm -f /tmp/unifi-network.tar.gz
    mkdir -p /usr/lib/unifi/data /usr/lib/unifi/logs /usr/lib/unifi/run
    cat > /etc/systemd/system/unifi-network.service <<'EOF'
[Unit]
Description=UniFi Network Controller %s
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

echo "UniFi Network %s running in CT ${CTID} (HTTPS Web UI on port 8443)."
`, info.NetworkVersion, info.UOSVersion, payloadName, info.JavaMajor, info.NetworkVersion, info.NetworkVersion)
}

func BuildNetworkContainer(uosBinaryPath, outDir string, opts BuildOptions) (BuildResult, error) {
	if opts.ImageRepo == "" {
		opts.ImageRepo = "unifi-network"
	}
	info, payloadPath, err := ExtractNetworkPayload(uosBinaryPath, outDir, opts.UOSVersionOverride)
	if err != nil {
		return BuildResult{}, err
	}

	payloadName := filepath.Base(payloadPath)
	res := BuildResult{
		Info:                     info,
		PayloadTarGz:             payloadPath,
		DockerfilePath:           filepath.Join(outDir, "Dockerfile"),
		EntrypointPath:           filepath.Join(outDir, "docker-entrypoint.sh"),
		ComposePath:              filepath.Join(outDir, "docker-compose.yml"),
		ExternalMongoComposePath: filepath.Join(outDir, "docker-compose.external-mongo.yml"),
		ProxmoxScriptPath:        filepath.Join(outDir, "proxmox-create-lxc.sh"),
	}

	writes := []struct {
		path string
		body string
		mode os.FileMode
	}{
		{res.DockerfilePath, renderDockerfile(info, payloadName), 0o644},
		{res.EntrypointPath, entrypointSH, 0o755},
		{res.ComposePath, renderCompose(opts.ImageRepo, info.NetworkVersion), 0o644},
		{res.ExternalMongoComposePath, renderExternalMongoCompose(opts.ImageRepo, info.NetworkVersion), 0o644},
		{res.ProxmoxScriptPath, renderProxmoxScript(info, payloadName), 0o755},
	}
	for _, w := range writes {
		if err := os.WriteFile(w.path, []byte(w.body), w.mode); err != nil {
			return BuildResult{}, err
		}
	}

	if opts.DockerBuildRuntime != "" {
		bin, err := exec.LookPath(opts.DockerBuildRuntime)
		if err != nil {
			return BuildResult{}, fmt.Errorf("%s not found on PATH: %w", opts.DockerBuildRuntime, err)
		}
		cmd := exec.Command(
			bin, "build",
			"-t", fmt.Sprintf("%s:%s", opts.ImageRepo, info.NetworkVersion),
			"-t", fmt.Sprintf("%s:latest", opts.ImageRepo),
			outDir,
		)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return BuildResult{}, err
		}
	}
	return res, nil
}
