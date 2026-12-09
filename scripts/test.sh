#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "1) Testing synthetic ELF+ZIP UniFi OS Server extraction..."
python3 - "$TMP_DIR" <<'PY'
import io, json, os, sys, tarfile, zipfile

tmp = sys.argv[1]

# Build a single-layer OCI/Docker tar with /usr/lib/unifi/lib/ace.jar + dpkg status
layer_buf = io.BytesIO()
with tarfile.open(fileobj=layer_buf, mode="w:gz") as lt:
    ace = b"fake-ace-jar-11.1.61"
    ti = tarfile.TarInfo("usr/lib/unifi/lib/ace.jar")
    ti.size = len(ace)
    lt.addfile(ti, io.BytesIO(ace))

    status = b"Package: unifi\nStatus: install ok installed\nVersion: 11.1.61-38169-1\n\n"
    si = tarfile.TarInfo("var/lib/dpkg/status")
    si.size = len(status)
    lt.addfile(si, io.BytesIO(status))

img_buf = io.BytesIO()
with tarfile.open(fileobj=img_buf, mode="w") as ot:
    lb = layer_buf.getvalue()
    li = tarfile.TarInfo("layer.tar.gz")
    li.size = len(lb)
    ot.addfile(li, io.BytesIO(lb))

    man = json.dumps([{"Layers": ["layer.tar.gz"]}]).encode()
    mi = tarfile.TarInfo("manifest.json")
    mi.size = len(man)
    ot.addfile(mi, io.BytesIO(man))

zip_buf = io.BytesIO()
with zipfile.ZipFile(zip_buf, "w") as zf:
    zf.writestr("unifi-os-image.tar", img_buf.getvalue())

elf_zip_path = os.path.join(tmp, "unifi-os-server-linux-x64")
with open(elf_zip_path, "wb") as f:
    f.write(b"\x7fELF" + b"\x00" * 64 + zip_buf.getvalue())
PY

"${ROOT_DIR}/build.sh" --input "${TMP_DIR}/unifi-os-server-linux-x64" --output "${TMP_DIR}/out-elf"
test -f "${TMP_DIR}/out-elf/unifi-network-11.1.61.tar.gz"
test -f "${TMP_DIR}/out-elf/Dockerfile"
test -f "${TMP_DIR}/out-elf/docker-compose.yml"
test -f "${TMP_DIR}/out-elf/docker-entrypoint.sh"
test -f "${TMP_DIR}/out-elf/proxmox-create-lxc.sh"
grep -q "unifi-network-11.1.61.tar.gz" "${TMP_DIR}/out-elf/docker-compose.yml"
echo "   PASS: synthetic ELF+ZIP extraction"

if command -v dpkg-deb >/dev/null 2>&1; then
    echo "2) Testing standalone .deb packaging..."
    "${ROOT_DIR}/build.sh" --input "${TMP_DIR}/unifi-os-server-linux-x64" --arch amd64 --output "${TMP_DIR}/out-deb" --deb-only
    DEB_FILE="${TMP_DIR}/out-deb/unifi-network-controller_11.1.61_amd64.deb"
    test -f "$DEB_FILE"
    dpkg-deb --info "$DEB_FILE" | grep -q "Package: unifi-network-controller"
    dpkg-deb --info "$DEB_FILE" | grep -q "Version: 11.1.61"
    dpkg-deb --contents "$DEB_FILE" | grep -q "./usr/lib/unifi/lib/ace.jar"
    dpkg-deb --contents "$DEB_FILE" | grep -q "./usr/local/bin/unifi-network-run"
    dpkg-deb --contents "$DEB_FILE" | grep -q "./lib/systemd/system/unifi-network.service"
    echo "   PASS: standalone .deb packaging"
fi

echo "All tests passed."
