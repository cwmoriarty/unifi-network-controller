#!/usr/bin/env bash
set -euo pipefail

# Backup or restore a Docker Compose UniFi Network 11.x stack (PostgreSQL + unifi-data).
# Usage:
#   ./scripts/backup.sh backup [output.tar.gz]
#   ./scripts/backup.sh restore <backup.tar.gz>

CMD="${1:-}"
COMPOSE_DIR="${COMPOSE_DIR:-.}"

usage() {
    echo "Usage: $0 backup [output.tar.gz] | restore <backup.tar.gz>" >&2
    exit 1
}

case "$CMD" in
    backup)
        OUT="${2:-unifi-backup-$(date +%Y%m%d-%H%M%S).tar.gz}"
        TMP_DIR="$(mktemp -d)"
        trap 'rm -rf "$TMP_DIR"' EXIT

        echo "Dumping PostgreSQL (port 5434) from unifi-db..."
        docker compose -f "${COMPOSE_DIR}/docker-compose.yml" exec -T unifi-db \
            pg_dumpall -p 5434 -U unifi_network_admin > "${TMP_DIR}/postgres.sql"

        if [[ -d "${COMPOSE_DIR}/unifi-data" ]]; then
            cp -a "${COMPOSE_DIR}/unifi-data" "${TMP_DIR}/unifi-data"
        fi

        tar -czf "$OUT" -C "$TMP_DIR" .
        echo "Backup written: ${OUT}"
        ;;
    restore)
        ARCHIVE="${2:-}"
        [[ -n "$ARCHIVE" && -f "$ARCHIVE" ]] || usage
        TMP_DIR="$(mktemp -d)"
        trap 'rm -rf "$TMP_DIR"' EXIT

        tar -xzf "$ARCHIVE" -C "$TMP_DIR"

        echo "Stopping unifi-network..."
        docker compose -f "${COMPOSE_DIR}/docker-compose.yml" stop unifi-network

        if [[ -f "${TMP_DIR}/postgres.sql" ]]; then
            echo "Restoring PostgreSQL..."
            docker compose -f "${COMPOSE_DIR}/docker-compose.yml" exec -T unifi-db \
                psql -p 5434 -U unifi_network_admin -d postgres < "${TMP_DIR}/postgres.sql"
        fi

        if [[ -d "${TMP_DIR}/unifi-data" ]]; then
            echo "Restoring unifi-data..."
            rm -rf "${COMPOSE_DIR}/unifi-data"
            cp -a "${TMP_DIR}/unifi-data" "${COMPOSE_DIR}/unifi-data"
        fi

        echo "Starting unifi-network..."
        docker compose -f "${COMPOSE_DIR}/docker-compose.yml" start unifi-network
        echo "Restore complete."
        ;;
    *)
        usage
        ;;
esac
