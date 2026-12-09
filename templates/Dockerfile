FROM eclipse-temurin:25-jre-noble

ARG UNIFI_VERSION=11.x
ARG UNIFI_PAYLOAD=unifi-network.tar.gz

LABEL org.opencontainers.image.title="UniFi Network Controller ${UNIFI_VERSION}" \
      org.opencontainers.image.version="${UNIFI_VERSION}"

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

COPY ${UNIFI_PAYLOAD} /tmp/unifi-network.tar.gz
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
