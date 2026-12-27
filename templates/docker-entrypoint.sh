#!/bin/bash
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

# Prevent UniFi from shutting down the sidecar mongod and trying to exec bin/mongod
if [ "$DB_MODE" = "postgresql" ] && [ ! -x "${BASE_DIR}/bin/mongod" ]; then
    set_prop "db.mongo.local" "false"
    set_prop "db.mongo.uri" "mongodb://127.0.0.1:27117/ace"
    set_prop "statdb.mongo.uri" "mongodb://127.0.0.1:27117/ace_stat"
    set_prop "unifi.db.name" "ace"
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
