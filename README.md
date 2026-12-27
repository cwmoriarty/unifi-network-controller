# unifi-network-controller

Standalone **UniFi Network Controller 11.x** (`amd64` and `arm64`) — Docker Compose, Debian/Ubuntu APT repository, Proxmox LXC helper, and auditable `build.sh` extractor without UniFi OS, `cgroup: host`, or RabbitMQ.

Landing page & APT repo: https://cwmoriarty.com/unifi-network-controller/

## Option 1: Docker Compose (Fastest — Prebuilt Multi-Arch GHCR Image)

```bash
curl -fsSLO https://raw.githubusercontent.com/cwmoriarty/unifi-network-controller/main/docker-compose.yml
docker compose up -d
```

Open `https://<host-ip>:8443`.

## Option 2: Debian / Ubuntu (One-Command GPG-Signed APT Install)

```bash
curl -fsSL https://cwmoriarty.com/unifi-network-controller/install.sh | sudo bash
```

Or add the GPG-signed APT repository manually (fingerprint `1EC2704691A04E80A199DBB547BBB6D0E20A3FD7`):

```bash
curl -fsSL https://cwmoriarty.com/unifi-network-controller/apt/unifi-network-controller.gpg \
  | sudo tee /usr/share/keyrings/unifi-network-controller.gpg >/dev/null
echo "deb [signed-by=/usr/share/keyrings/unifi-network-controller.gpg] https://cwmoriarty.com/unifi-network-controller/apt ./" \
  | sudo tee /etc/apt/sources.list.d/unifi-network-controller.list
sudo apt update && sudo apt install -y unifi-network-controller
```

Or download a `.deb` directly from [GitHub Releases](https://github.com/cwmoriarty/unifi-network-controller/releases).

> **Runtime requirements:** UniFi Network 11.x requires Java 25 (`temurin-25-jre` or `openjdk-25-jre-headless`), PostgreSQL on port `5434`, and MongoDB 8.0 on `127.0.0.1:27117`. The package creates an isolated PostgreSQL `unifi` cluster on port `5434` so it does not touch your host's default `main` cluster.

## Option 3: Build Locally from Ubiquiti (Zero Redistribution)

```bash
git clone https://github.com/cwmoriarty/unifi-network-controller.git
cd unifi-network-controller
./build.sh
cd out
docker compose up -d --build
```

`build.sh` downloads directly from `fw-download.ubnt.com`, verifies Ubiquiti's SHA-256 checksum, extracts `/usr/lib/unifi` (with automatic fallback to Ubiquiti's UniFi OS Server ELF+ZIP installer if the `uos-deb13` feed is unavailable), caches the verified tree for ~1s repeat runs, and generates `Dockerfile`, `docker-compose.yml`, and `proxmox-create-lxc.sh`.

```bash
./build.sh --list                                   # list Ubiquiti uos-deb and uos-installer releases
./build.sh --source uos-installer --output ./out    # extract from full UniFi OS Server ELF+ZIP
./build.sh --input ./unifi-os-server-linux-x64      # extract from a local installer or .deb
./build.sh --arch arm64 --output ./dist --deb-only  # build a standalone .deb locally
```

## Backup & Restore (Docker Compose)

```bash
./scripts/backup.sh backup unifi-backup.tar.gz
./scripts/backup.sh restore unifi-backup.tar.gz
```

## Verifying Integrity

Every `.deb` and `checksums.txt` in GitHub Releases is built by GitHub Actions directly from Ubiquiti's SHA-256-verified release and signed with SLSA build provenance (`actions/attest-build-provenance`):

```bash
sha256sum -c checksums.txt --ignore-missing
gh attestation verify unifi-network-controller_<ver>_amd64.deb --repo cwmoriarty/unifi-network-controller
```

## License

MIT License for the scripts and templates in this repository. UniFi Network and UniFi OS Server are proprietary software distributed by Ubiquiti Inc. via https://ui.com/download.
