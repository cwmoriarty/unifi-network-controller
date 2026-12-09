# unifi-network-controller

Single-binary CLI for **Windows, Linux (`x64`/`arm64`), and macOS (`x64`/`arm64`)** that extracts **only** the standalone UniFi Network Controller (`/usr/lib/unifi`) from Ubiquiti's published **UniFi OS Server** Linux binary on [ui.com/download](https://ui.com/download).

No UniFi OS, no systemd, no `cgroup: host`, no PostgreSQL, and no RabbitMQ.

## Download

Grab the prebuilt binary for your OS and architecture from [GitHub Releases](https://github.com/cwmoriarty/unifi-network-controller/releases):

- **Linux (`.deb`):** `unifi-network-controller_<ver>_amd64.deb`, `arm64.deb` (`sudo apt install ./unifi-network-controller_*.deb`)
- **Linux (`.tar.gz`):** `unifi-network-controller_<ver>_linux_amd64.tar.gz`, `linux_arm64.tar.gz`
- **macOS:** `unifi-network-controller_<ver>_darwin_arm64.tar.gz` (Apple Silicon), `darwin_amd64.tar.gz` (Intel)
- **Windows:** `unifi-network-controller_<ver>_windows_amd64.zip`, `windows_arm64.zip`

## Usage

### 1. List published UniFi OS Server releases on `ui.com/download`

```bash
unifi-network-controller releases
```

### 2. Inspect bundled Network version and Java requirement

```bash
unifi-network-controller inspect --version latest --arch amd64
# or against a local binary:
unifi-network-controller inspect --input ./unifi-os-server-linux-x64
```

### 3. Extract `/usr/lib/unifi` + generate Docker / Compose / Proxmox LXC files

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

To extract only the `/usr/lib/unifi` `.tar.gz` archive without generating container files:

```bash
unifi-network-controller extract --input ./unifi-os-server-linux-x64 --output ./out
```

## Verifying Integrity

- **CLI binaries:** Every release built by GitHub Actions includes `checksums.txt` and SLSA build provenance attestations (`actions/attest-build-provenance`). Verify any downloaded asset with:
  ```bash
  sha256sum -c checksums.txt --ignore-missing
  gh attestation verify unifi-network-controller_11.1.61_amd64.deb --repo cwmoriarty/unifi-network-controller
  ```
- **Ubiquiti payload:** This repository never redistributes Ubiquiti binaries. The CLI downloads directly from `https://fw-download.ubnt.com` and verifies Ubiquiti's published `sha256_checksum` before extraction.

## Build from Source

Requires Go 1.24+ (zero external dependencies):

```bash
go test -v ./...
go build -o unifi-network-controller ./cmd/unifi-network-controller
```

## License

MIT License for the code in this repository. UniFi OS Server and UniFi Network are proprietary software distributed by Ubiquiti Inc. via https://ui.com/download.
