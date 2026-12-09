# unifi-network-controller

Standalone **UniFi Network Controller 11.x** extractor script, Docker Compose stack, Proxmox LXC helper, and prebuilt `amd64`/`arm64` Debian packages—with no UniFi OS, no `cgroup: host`, and no RabbitMQ.

## Option 1: Install the Prebuilt Debian Package (`amd64` / `arm64`)

Download the latest `.deb` from [GitHub Releases](https://github.com/cwmoriarty/unifi-network-controller/releases) (built automatically in GitHub Actions directly from Ubiquiti's SHA-256-verified release):

```bash
sudo apt install ./unifi-network-controller_<ver>_amd64.deb
# or for ARM64:
sudo apt install ./unifi-network-controller_<ver>_arm64.deb
```

> **Runtime dependencies:** UniFi Network 11.x requires Java 25 (`temurin-25-jre` or `openjdk-25-jre-headless`), PostgreSQL on port `5434`, and MongoDB 8.0 on `127.0.0.1:27117`. The package's `postinst` script configures PostgreSQL/MongoDB ports and enables `unifi-network.service`.

## Option 2: Run in Docker Compose (Linux / macOS / WSL2)

```bash
git clone https://github.com/cwmoriarty/unifi-network-controller.git
cd unifi-network-controller
./build.sh
cd out
docker compose up -d --build
```

Open `https://<host-ip>:8443`.

`build.sh` downloads Ubiquiti's official `11.x` release from `fw-update.ui.com`, verifies Ubiquiti's SHA-256 checksum, extracts `/usr/lib/unifi`, and generates `Dockerfile`, `docker-compose.yml` (Java 25 + PostgreSQL 14 on `5434` + MongoDB 8.0 on `27117`), and `proxmox-create-lxc.sh`.

### Other `build.sh` Options

```bash
# List available 11.x releases from Ubiquiti
./build.sh --list

# Target a specific architecture or version
./build.sh --arch arm64 --version 11.1.61 --output ./out

# Extract from a local .deb or UniFi OS Server ELF+ZIP installer
./build.sh --input ./unifi-os-server-linux-x64 --output ./out

# Build your own standalone .deb locally (on Debian/Ubuntu)
./build.sh --arch amd64 --output ./dist --deb-only
```

## Verifying Integrity

Every `.deb` and `checksums.txt` in GitHub Releases is built by GitHub Actions directly from Ubiquiti's official download (verifying Ubiquiti's published `sha256_checksum`) and signed with SLSA build provenance (`actions/attest-build-provenance`):

```bash
sha256sum -c checksums.txt --ignore-missing
gh attestation verify unifi-network-controller_11.1.61_amd64.deb --repo cwmoriarty/unifi-network-controller
```

## License

MIT License for the scripts and templates in this repository. UniFi Network and UniFi OS Server are proprietary software distributed by Ubiquiti Inc. via https://ui.com/download.
