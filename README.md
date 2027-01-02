# unifi-network-controller

Standalone **UniFi Network Controller 11.x** (`amd64` and `arm64`) — Docker Compose, GPG-signed Debian/Ubuntu APT installer, Proxmox LXC helper, and auditable `build.sh` extractor without UniFi OS, `cgroup: host`, or RabbitMQ.

> **Zero Redistribution:** This repository, its GitHub Releases, and its APT repository contain only MIT-licensed scripts, templates, and packaging metadata (~10 KB). No Ubiquiti binaries are hosted or redistributed. Ubiquiti's official release is downloaded directly from `fw-download.ubnt.com` on your machine and verified against Ubiquiti's published SHA-256 checksum at install or build time. See [NOTICE](NOTICE).

Landing page & signed APT repo: https://cwmoriarty.com/unifi-network-controller/

## Option 1: Docker Compose (Fetch-on-Build)

```bash
git clone https://github.com/cwmoriarty/unifi-network-controller.git
cd unifi-network-controller
docker compose up -d --build
```

Open `https://<host-ip>:8443`. The `Dockerfile` downloads and SHA-256-verifies Ubiquiti's latest `11.x` release directly from Ubiquiti on your machine.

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

During `apt install`, the package fetches and verifies Ubiquiti's official `11.x` release directly from Ubiquiti, creates an isolated PostgreSQL `unifi` cluster on port `5434` (leaving your host's default `main` cluster untouched), and enables `unifi-network.service`.

## Option 3: Custom Build / Proxmox LXC (`build.sh`)

```bash
./build.sh --list                                   # list Ubiquiti uos-deb and uos-installer releases
./build.sh --output ./out                           # extract + generate Docker, Compose, and Proxmox LXC files
./out/proxmox-create-lxc.sh                         # deploy into an unprivileged Ubuntu 24.04 LXC on Proxmox VE
./build.sh --source uos-installer --output ./out    # extract from full UniFi OS Server ELF+ZIP
./build.sh --input ./unifi-os-server-linux-x64      # extract from a local installer or .deb
./build.sh --version latest --output ./dist --deb-only  # build the fetch-on-install _all.deb locally
```

`build.sh` caches the verified extracted tree locally (~1s warm reruns) and automatically falls back to Ubiquiti's full UniFi OS Server ELF+ZIP installer if the `uos-deb13` feed is ever unavailable.

## Backup & Restore (Docker Compose)

```bash
./scripts/backup.sh backup unifi-backup.tar.gz
./scripts/backup.sh restore unifi-backup.tar.gz
```

## Verifying Integrity

- **Installer `.deb`:** Built in GitHub Actions with `checksums.txt` and SLSA build provenance (`actions/attest-build-provenance`):
  ```bash
  sha256sum -c checksums.txt --ignore-missing
  gh attestation verify unifi-network-controller_<ver>_all.deb --repo cwmoriarty/unifi-network-controller
  ```
- **APT repository:** Signed with RSA-4096 key `1EC2704691A04E80A199DBB547BBB6D0E20A3FD7` (`InRelease` + `Release.gpg`).
- **Ubiquiti payload:** Downloaded directly from `fw-download.ubnt.com` and verified against Ubiquiti's published `sha256_checksum` before extraction.

## License & Legal Notice

MIT License for the scripts and templates in this repository. No Ubiquiti binaries are redistributed. UniFi Network and UniFi OS Server are proprietary software of Ubiquiti Inc. (https://ui.com/download); see [NOTICE](NOTICE).
