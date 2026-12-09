#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
FW_API_URL="${UNIFI_FW_API_URL:-https://fw-update.ui.com/api/firmware-latest?filter=eq~~product~~unifi}"

VERSION="latest"
ARCH=""
INPUT_PATH=""
OUT_DIR="./out"
LIST_ONLY=0
BUILD_DEB=0
DEB_ONLY=0

usage() {
    cat <<'EOF'
Usage: ./build.sh [options]

Downloads Ubiquiti's official UniFi Network 11.x package (verifying SHA-256),
extracts /usr/lib/unifi, and generates standalone Docker, Compose, Proxmox LXC,
and/or Debian (.deb) files.

Options:
  --list                List available Ubiquiti 11.x releases and exit
  --version <ver>       Version to fetch (default: latest)
  --arch <amd64|arm64>  Target architecture (default: host arch)
  --input <path>        Use a local .deb or UniFi OS Server ELF+ZIP binary
  --output <dir>        Output directory (default: ./out)
  --deb                 Also build a standalone Debian .deb package
  --deb-only            Only build the standalone Debian .deb package
  -h, --help            Show this help
EOF
}

detect_arch() {
    case "$(uname -m)" in
        x86_64|amd64) echo "amd64" ;;
        aarch64|arm64) echo "arm64" ;;
        *) echo "Unsupported architecture: $(uname -m)" >&2; exit 1 ;;
    esac
}

sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    else
        shasum -a 256 "$1" | awk '{print $1}'
    fi
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --list) LIST_ONLY=1; shift ;;
        --version) VERSION="$2"; shift 2 ;;
        --arch) ARCH="$2"; shift 2 ;;
        --input) INPUT_PATH="$2"; shift 2 ;;
        --output) OUT_DIR="$2"; shift 2 ;;
        --deb) BUILD_DEB=1; shift ;;
        --deb-only) BUILD_DEB=1; DEB_ONLY=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) echo "Unknown option: $1" >&2; usage; exit 1 ;;
    esac
done

if [[ -z "$ARCH" ]]; then
    ARCH="$(detect_arch)"
fi
if [[ "$ARCH" != "amd64" && "$ARCH" != "arm64" ]]; then
    echo "Error: --arch must be amd64 or arm64 (got: $ARCH)" >&2
    exit 1
fi

query_ubiquiti() {
    local mode="$1"
    local req_arch="$2"
    local req_ver="$3"
    local feed_json
    feed_json="$(curl -fsSL "$FW_API_URL")"
    python3 -c '
import json, re, sys

mode, req_arch, req_ver = sys.argv[1], sys.argv[2], sys.argv[3]
data = json.load(sys.stdin)
items = data.get("_embedded", {}).get("firmware", [])

def norm_ver(v):
    v = v.lstrip("v")
    m = re.match(r"(\d+\.\d+\.\d+)", v)
    return m.group(1) if m else v

def ver_key(v):
    return tuple(int(p) for p in re.findall(r"\d+", v))

entries = []
for item in items:
    plat = item.get("platform", "")
    if not plat.startswith("uos-deb13-"):
        continue
    arch = plat.split("uos-deb13-", 1)[1]
    url = item.get("_links", {}).get("data", {}).get("href", "")
    sha = item.get("sha256_checksum", "").strip().lower()
    ver = norm_ver(item.get("version", ""))
    if url and ver:
        entries.append((ver, arch, sha, url))

entries.sort(key=lambda e: (ver_key(e[0]), e[1]), reverse=True)

if mode == "list":
    for ver, arch, sha, url in entries:
        print(f"{ver}\t{arch}\t{sha[:16]}...\t{url}")
    sys.exit(0)

matches = [e for e in entries if e[1] == req_arch]
if req_ver != "latest":
    req_norm = norm_ver(req_ver)
    matches = [e for e in matches if e[0] == req_norm]

if not matches:
    print(f"Error: no uos-deb13 release found for arch={req_arch} version={req_ver}", file=sys.stderr)
    sys.exit(1)

ver, arch, sha, url = matches[0]
print(f"{ver}\t{sha}\t{url}")
' "$mode" "$req_arch" "$req_ver" <<<"$feed_json"
}

if [[ "$LIST_ONLY" -eq 1 ]]; then
    query_ubiquiti "list" "$ARCH" "$VERSION"
    exit 0
fi

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

mkdir -p "$OUT_DIR"
STAGING_ROOT="${WORK_DIR}/rootfs"
mkdir -p "$STAGING_ROOT"

DETECTED_VERSION=""
SOURCE_LABEL="Ubiquiti uos-deb13-${ARCH}"

extract_from_deb() {
    local deb_file="$1"
    local extract_dir="${WORK_DIR}/deb_unpack"
    mkdir -p "$extract_dir"

    if command -v dpkg-deb >/dev/null 2>&1; then
        DETECTED_VERSION="$(dpkg-deb -f "$deb_file" Version | sed -E 's/^v?([0-9]+\.[0-9]+\.[0-9]+).*/\1/')"
        dpkg-deb --fsys-tarfile "$deb_file" | tar -xf - -C "$STAGING_ROOT" ./usr/lib/unifi 2>/dev/null \
            || dpkg-deb --fsys-tarfile "$deb_file" | tar -xf - -C "$STAGING_ROOT" usr/lib/unifi
    else
        (cd "$extract_dir" && ar x "$deb_file")
        local data_tar
        data_tar="$(find "$extract_dir" -maxdepth 1 -name 'data.tar.*' | head -n 1)"
        if [[ -z "$data_tar" ]]; then
            echo "Error: data.tar.* not found inside $deb_file" >&2
            exit 1
        fi
        tar -xf "$data_tar" -C "$STAGING_ROOT" ./usr/lib/unifi 2>/dev/null \
            || tar -xf "$data_tar" -C "$STAGING_ROOT" usr/lib/unifi
        local ctrl_tar
        ctrl_tar="$(find "$extract_dir" -maxdepth 1 -name 'control.tar.*' | head -n 1)"
        if [[ -n "$ctrl_tar" ]]; then
            mkdir -p "${extract_dir}/ctrl"
            tar -xf "$ctrl_tar" -C "${extract_dir}/ctrl"
            if [[ -f "${extract_dir}/ctrl/control" ]]; then
                DETECTED_VERSION="$(awk '/^Version:/ {print $2; exit}' "${extract_dir}/ctrl/control" | sed -E 's/^v?([0-9]+\.[0-9]+\.[0-9]+).*/\1/')"
            fi
        fi
    fi
}

extract_from_uos_elf_zip() {
    local bin_file="$1"
    DETECTED_VERSION="$(python3 - "$bin_file" "$STAGING_ROOT" <<'PY'
import io, json, os, re, sys, tarfile, zipfile

bin_path, out_root = sys.argv[1], sys.argv[2]

def find_zip_offset(path):
    with open(path, "rb") as f:
        data = f.read()
    eocd = data.rfind(b"PK\x05\x06")
    if eocd < 0:
        raise RuntimeError("No ZIP footer found in input file")
    return eocd

find_zip_offset(bin_path)

with zipfile.ZipFile(bin_path, "r") as zf:
    tar_names = [n for n in zf.namelist() if n.endswith(".tar") or n.endswith(".tar.gz")]
    if not tar_names:
        raise RuntimeError("No container image tarball found inside UniFi OS Server binary")
    img_name = next((n for n in tar_names if "unifi-os" in n.lower()), tar_names[0])
    img_bytes = zf.read(img_name)

layers = []
with tarfile.open(fileobj=io.BytesIO(img_bytes), mode="r:*") as outer:
    names = {m.name: m for m in outer.getmembers()}
    if "manifest.json" in names:
        manifest = json.load(outer.extractfile(names["manifest.json"]))
        layer_paths = manifest[0].get("Layers", [])
        for lp in layer_paths:
            if lp in names:
                layers.append(outer.extractfile(names[lp]).read())
    elif "index.json" in names:
        idx = json.load(outer.extractfile(names["index.json"]))
        dig = idx["manifests"][0]["digest"].split(":", 1)[1]
        m_path = f"blobs/sha256/{dig}"
        man = json.load(outer.extractfile(names[m_path]))
        for l in man.get("layers", []):
            ldig = l["digest"].split(":", 1)[1]
            lp = f"blobs/sha256/{ldig}"
            if lp in names:
                layers.append(outer.extractfile(names[lp]).read())
    else:
        raise RuntimeError("Unsupported OCI/Docker archive layout in UniFi OS Server binary")

seen = set()
whiteouts = set()
detected_ver = ""

for layer_bytes in reversed(layers):
    with tarfile.open(fileobj=io.BytesIO(layer_bytes), mode="r:*") as lt:
        for m in lt.getmembers():
            rel = m.name.lstrip("./")
            if rel == "var/lib/dpkg/status" and not detected_ver and m.isfile():
                txt = lt.extractfile(m).read().decode("utf-8", errors="ignore")
                for block in txt.split("\n\n"):
                    if "Package: unifi\n" in block:
                        vm = re.search(r"^Version:\s*v?(\d+\.\d+\.\d+)", block, re.M)
                        if vm:
                            detected_ver = vm.group(1)
                            break
            if not (rel == "usr/lib/unifi" or rel.startswith("usr/lib/unifi/")):
                continue
            base = os.path.basename(rel)
            parent = os.path.dirname(rel)
            if base == ".wh..wh..opq":
                whiteouts.add(parent)
                continue
            if base.startswith(".wh."):
                whiteouts.add(os.path.join(parent, base[4:]))
                continue
            if any(rel == w or rel.startswith(w + "/") for w in whiteouts):
                continue
            if rel in seen:
                continue
            seen.add(rel)
            dest = os.path.join(out_root, rel)
            if m.isdir():
                os.makedirs(dest, exist_ok=True)
            elif m.issym():
                os.makedirs(os.path.dirname(dest), exist_ok=True)
                if not os.path.lexists(dest):
                    os.symlink(m.linkname, dest)
            elif m.isfile():
                os.makedirs(os.path.dirname(dest), exist_ok=True)
                with lt.extractfile(m) as src, open(dest, "wb") as dst:
                    dst.write(src.read())
                os.chmod(dest, m.mode & 0o777)

print(detected_ver or "unknown")
PY
)"
}

if [[ -n "$INPUT_PATH" ]]; then
    if [[ ! -f "$INPUT_PATH" ]]; then
        echo "Error: input file not found: $INPUT_PATH" >&2
        exit 1
    fi
    SOURCE_LABEL="$(basename "$INPUT_PATH")"
    if [[ "$INPUT_PATH" == *.deb ]] || head -c 8 "$INPUT_PATH" | grep -q '!<arch>'; then
        echo "Extracting /usr/lib/unifi from local .deb: $INPUT_PATH"
        extract_from_deb "$INPUT_PATH"
    else
        echo "Extracting /usr/lib/unifi from UniFi OS Server binary: $INPUT_PATH"
        extract_from_uos_elf_zip "$INPUT_PATH"
    fi
else
    echo "Resolving Ubiquiti uos-deb13-${ARCH} (version: ${VERSION})..."
    IFS=$'\t' read -r RESOLVED_VER EXPECTED_SHA DOWNLOAD_URL < <(query_ubiquiti "resolve" "$ARCH" "$VERSION")
    DEB_FILE="${WORK_DIR}/unifi_${RESOLVED_VER}_${ARCH}.deb"
    echo "Downloading UniFi Network ${RESOLVED_VER} (${ARCH})..."
    curl -fsSL -o "$DEB_FILE" "$DOWNLOAD_URL"

    if [[ -n "$EXPECTED_SHA" ]]; then
        ACTUAL_SHA="$(sha256_file "$DEB_FILE")"
        if [[ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]]; then
            echo "Error: SHA-256 mismatch!" >&2
            echo "  expected: $EXPECTED_SHA" >&2
            echo "  actual:   $ACTUAL_SHA" >&2
            exit 1
        fi
        echo "SHA-256 verified: ${ACTUAL_SHA}"
    fi

    extract_from_deb "$DEB_FILE"
    if [[ -z "$DETECTED_VERSION" || "$DETECTED_VERSION" == "unknown" ]]; then
        DETECTED_VERSION="$RESOLVED_VER"
    fi
fi

if [[ ! -f "${STAGING_ROOT}/usr/lib/unifi/lib/ace.jar" ]]; then
    echo "Error: /usr/lib/unifi/lib/ace.jar not found after extraction" >&2
    exit 1
fi

if [[ -z "$DETECTED_VERSION" || "$DETECTED_VERSION" == "unknown" ]]; then
    DETECTED_VERSION="${VERSION#v}"
fi
if [[ "$DETECTED_VERSION" == "latest" ]]; then
    DETECTED_VERSION="11.0.0"
fi

echo "Extracted UniFi Network ${DETECTED_VERSION} from ${SOURCE_LABEL}"

if [[ "$DEB_ONLY" -eq 0 ]]; then
    PAYLOAD_NAME="unifi-network-${DETECTED_VERSION}.tar.gz"
    echo "Writing payload tarball: ${OUT_DIR}/${PAYLOAD_NAME}"
    tar -czf "${OUT_DIR}/${PAYLOAD_NAME}" -C "$STAGING_ROOT" usr/lib/unifi

    cp "${SCRIPT_DIR}/templates/Dockerfile" "${OUT_DIR}/Dockerfile"
    cp "${SCRIPT_DIR}/templates/docker-entrypoint.sh" "${OUT_DIR}/docker-entrypoint.sh"
    chmod 0755 "${OUT_DIR}/docker-entrypoint.sh"

    sed -e "s|__UNIFI_VERSION__|${DETECTED_VERSION}|g" \
        -e "s|__UNIFI_PAYLOAD__|${PAYLOAD_NAME}|g" \
        "${SCRIPT_DIR}/templates/docker-compose.yml" > "${OUT_DIR}/docker-compose.yml"

    sed -e "s|__UNIFI_VERSION__|${DETECTED_VERSION}|g" \
        -e "s|__UNIFI_PAYLOAD__|${PAYLOAD_NAME}|g" \
        "${SCRIPT_DIR}/templates/proxmox-create-lxc.sh" > "${OUT_DIR}/proxmox-create-lxc.sh"
    chmod 0755 "${OUT_DIR}/proxmox-create-lxc.sh"

    echo "Generated Docker, Compose, and Proxmox LXC files in ${OUT_DIR}"
fi

if [[ "$BUILD_DEB" -eq 1 ]]; then
    if ! command -v dpkg-deb >/dev/null 2>&1; then
        echo "Error: dpkg-deb is required to build .deb packages (run on Debian/Ubuntu or GitHub Actions)" >&2
        exit 1
    fi
    PKG_ROOT="${WORK_DIR}/deb_pkg"
    mkdir -p "${PKG_ROOT}/DEBIAN" \
             "${PKG_ROOT}/usr/lib" \
             "${PKG_ROOT}/usr/local/bin" \
             "${PKG_ROOT}/lib/systemd/system"

    cp -a "${STAGING_ROOT}/usr/lib/unifi" "${PKG_ROOT}/usr/lib/unifi"
    cp "${SCRIPT_DIR}/templates/docker-entrypoint.sh" "${PKG_ROOT}/usr/local/bin/unifi-network-run"
    chmod 0755 "${PKG_ROOT}/usr/local/bin/unifi-network-run"
    cp "${SCRIPT_DIR}/templates/deb/unifi-network.service" "${PKG_ROOT}/lib/systemd/system/unifi-network.service"
    chmod 0644 "${PKG_ROOT}/lib/systemd/system/unifi-network.service"
    cp "${SCRIPT_DIR}/templates/deb/postinst" "${PKG_ROOT}/DEBIAN/postinst"
    cp "${SCRIPT_DIR}/templates/deb/prerm" "${PKG_ROOT}/DEBIAN/prerm"
    chmod 0755 "${PKG_ROOT}/DEBIAN/postinst" "${PKG_ROOT}/DEBIAN/prerm"

    INSTALLED_KB="$(du -sk "${PKG_ROOT}/usr" | awk '{print $1}')"
    cat > "${PKG_ROOT}/DEBIAN/control" <<EOF
Package: unifi-network-controller
Version: ${DETECTED_VERSION}
Section: net
Priority: optional
Architecture: ${ARCH}
Installed-Size: ${INSTALLED_KB}
Maintainer: cwmoriarty <https://github.com/cwmoriarty/unifi-network-controller>
Depends: ca-certificates, curl, binutils, libcap2, postgresql
Recommends: temurin-25-jre | openjdk-25-jre-headless, mongodb-org-server
Description: Standalone UniFi Network Controller ${DETECTED_VERSION}
 Extracted from Ubiquiti's official UniFi OS Network release without UniFi OS
 or RabbitMQ. Includes a standalone systemd unit and runtime wrapper.
EOF

    DEB_OUT="${OUT_DIR}/unifi-network-controller_${DETECTED_VERSION}_${ARCH}.deb"
    dpkg-deb --root-owner-group --build "${PKG_ROOT}" "${DEB_OUT}"
    echo "Built standalone Debian package: ${DEB_OUT}"
fi
