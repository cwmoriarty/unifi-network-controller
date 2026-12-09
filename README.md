# unifi-network-controller

Open-source, single-binary CLI for **Windows, Linux (`x64`/`arm64`), and macOS (`x64`/`arm64`)** that downloads Ubiquiti's official UniFi OS Network package (e.g. `11.1.61` from `fw-update.ui.com` or a local UniFi OS Server binary), verifies Ubiquiti's SHA-256 checksum, extracts **only** `/usr/lib/unifi`, and generates standalone Docker, Compose, and Proxmox LXC files—no UniFi OS, no systemd, no `cgroup: host`, and no RabbitMQ.

For **UniFi Network 11.x**, the generated `docker-compose.yml` automatically wires Java 25, PostgreSQL 14 (`localhost:5434`), and MongoDB 8.0 (`127.0.0.1:27117`) so `https://<host-ip>:8443` boots cleanly out of the box (verified by CI on every change).

> **Note:** The `.deb`, `.tar.gz`, and `.zip` assets in GitHub Releases install the `unifi-network-controller` **extractor CLI** (`/usr/bin/unifi-network-controller`). They do **not** contain or redistribute Ubiquiti software. Run `unifi-network-controller build` on your machine to fetch and extract Ubiquiti's official release directly from `fw-download.ubnt.com`.

## 1. Install the CLI

Download the release asset for your platform from [GitHub Releases](https://github.com/cwmoriarty/unifi-network-controller/releases):

- **Debian / Ubuntu (`.deb`):** `sudo apt install ./unifi-network-controller_<ver>_amd64.deb` (or `arm64.deb`)
- **Linux (`.tar.gz`):** `unifi-network-controller_<ver>_linux_amd64.tar.gz`, `linux_arm64.tar.gz`
- **macOS (`.tar.gz`):** `unifi-network-controller_<ver>_darwin_arm64.tar.gz`, `darwin_amd64.tar.gz`
- **Windows (`.zip`):** `unifi-network-controller_<ver>_windows_amd64.zip`, `windows_arm64.zip`

## 2. Extract and Run the Controller

### List available releases from Ubiquiti

```bash
unifi-network-controller releases
# Or list full UniFi OS Server installers from ui.com/download:
unifi-network-controller releases --source uos-installer
```

### Extract `/usr/lib/unifi` + generate Docker, Compose, and Proxmox LXC files

```bash
unifi-network-controller build --version latest --arch amd64 --output ./out
cd ./out
docker compose up -d --build
```

Open `https://<host-ip>:8443`.

For an external `mongo:8.0` sidecar container:

```bash
cd ./out
docker compose -f docker-compose.external-mongo.yml up -d --build
```

### Extract from a local UniFi OS Server binary or `.deb`

```bash
unifi-network-controller inspect --input ./unifi-os-server-linux-x64
unifi-network-controller build --input ./unifi-os-server-linux-x64 --output ./out
```

To extract only the `/usr/lib/unifi` `.tar.gz` archive without generating container files:

```bash
unifi-network-controller extract --version latest --output ./out
```

## Verifying Integrity

- **CLI binaries:** Every release built by GitHub Actions includes `checksums.txt` and SLSA build provenance attestations (`actions/attest-build-provenance`). Verify any downloaded asset with:
  ```bash
  sha256sum -c checksums.txt --ignore-missing
  gh attestation verify unifi-network-controller_11.1.61_amd64.deb --repo cwmoriarty/unifi-network-controller
  ```
- **Ubiquiti payload:** This repository never redistributes Ubiquiti binaries. The CLI downloads directly from `https://fw-download.ubnt.com` and verifies Ubiquiti's published `sha256_checksum` before extraction.

## Build from Source

Requires Go 1.24+:

```bash
go test -v ./...
go build -o unifi-network-controller ./cmd/unifi-network-controller
```

## License

MIT License for the code in this repository. UniFi OS Server and UniFi Network are proprietary software distributed by Ubiquiti Inc. via https://ui.com/download.
