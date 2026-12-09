#!/usr/bin/env bash
set -euo pipefail

# Build a standard Debian .deb package for unifi-network-controller.
# Usage: scripts/build-deb.sh <version> <arch: amd64|arm64> <binary-path> <out-deb-path>

VERSION="${1#v}"
ARCH="$2"
BIN_PATH="$3"
OUT_DEB="$4"

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

PKG_ROOT="${WORK_DIR}/pkg"
mkdir -p "${PKG_ROOT}/DEBIAN" \
         "${PKG_ROOT}/usr/bin" \
         "${PKG_ROOT}/usr/share/doc/unifi-network-controller"

install -m 0755 "${BIN_PATH}" "${PKG_ROOT}/usr/bin/unifi-network-controller"
install -m 0644 "${REPO_ROOT}/README.md" "${PKG_ROOT}/usr/share/doc/unifi-network-controller/README.md"
install -m 0644 "${REPO_ROOT}/LICENSE" "${PKG_ROOT}/usr/share/doc/unifi-network-controller/copyright"

INSTALLED_KB="$(du -sk "${PKG_ROOT}/usr" | awk '{print $1}')"

cat > "${PKG_ROOT}/DEBIAN/control" <<EOF
Package: unifi-network-controller
Version: ${VERSION}
Section: net
Priority: optional
Architecture: ${ARCH}
Installed-Size: ${INSTALLED_KB}
Maintainer: cwmoriarty <1413232+cwmoriarty@users.noreply.github.com>
Homepage: https://github.com/cwmoriarty/unifi-network-controller
Description: Extract standalone UniFi Network Controller from UniFi OS Server
 Single-binary CLI that extracts /usr/lib/unifi from Ubiquiti's UniFi OS
 Server releases and uos-deb13 update feed into standalone Docker and LXC
 container artifacts.
EOF

mkdir -p "$(dirname "${OUT_DEB}")"

if command -v dpkg-deb >/dev/null 2>&1; then
    dpkg-deb --build --root-owner-group "${PKG_ROOT}" "${OUT_DEB}" >/dev/null
else
    python3 - "${PKG_ROOT}" "${OUT_DEB}" <<'PY'
import gzip, io, os, pathlib, sys, tarfile

pkg_root = pathlib.Path(sys.argv[1])
out_deb = pathlib.Path(sys.argv[2])

def tar_gz_dir(root: pathlib.Path, skip_top: set[str] | None = None) -> bytes:
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w", format=tarfile.GNU_FORMAT) as tf:
        for p in sorted(root.rglob("*")):
            rel = p.relative_to(root)
            if skip_top and rel.parts[0] in skip_top:
                continue
            arcname = "./" + rel.as_posix()
            ti = tarfile.TarInfo(name=arcname)
            st = p.stat()
            ti.uid = 0
            ti.gid = 0
            ti.uname = "root"
            ti.gname = "root"
            ti.mtime = 1764000000
            if p.is_dir():
                ti.type = tarfile.DIRTYPE
                ti.mode = 0o755
                tf.addfile(ti)
            else:
                data = p.read_bytes()
                ti.type = tarfile.REGTYPE
                ti.mode = 0o755 if (st.st_mode & 0o111) else 0o644
                ti.size = len(data)
                tf.addfile(ti, io.BytesIO(data))
    gz_buf = io.BytesIO()
    with gzip.GzipFile(filename="", mode="wb", fileobj=gz_buf, mtime=0) as gz:
        gz.write(raw.getvalue())
    return gz_buf.getvalue()

control_gz = tar_gz_dir(pkg_root / "DEBIAN")
data_gz = tar_gz_dir(pkg_root, skip_top={"DEBIAN"})

def ar_member(name: str, data: bytes) -> bytes:
    hdr = f"{name:<16}{0:<12}{0:<6}{0:<6}{0o100644:<8o}{len(data):<10}`\n".encode("ascii")
    pad = b"\n" if len(data) % 2 == 1 else b""
    return hdr + data + pad

out_deb.write_bytes(
    b"!<arch>\n"
    + ar_member("debian-binary", b"2.0\n")
    + ar_member("control.tar.gz", control_gz)
    + ar_member("data.tar.gz", data_gz)
)
PY
fi
