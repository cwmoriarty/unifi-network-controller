#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
FW_DEB_API_URL="${UNIFI_FW_API_URL:-https://fw-update.ui.com/api/firmware-latest?filter=eq~~product~~unifi}"
FW_UOS_API_URL="${UNIFI_UOS_API_URL:-https://fw-update.ui.com/api/firmware-latest?filter=eq~~product~~unifi-os-server}"
CACHE_DIR="${UNIFI_CACHE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/unifi-network-controller}"

VERSION="latest"
SOURCE="auto"
ARCH=""
INPUT_PATH=""
OUT_DIR="./out"
LIST_ONLY=0
BUILD_DEB=0
DEB_ONLY=0
USE_CACHE=1

usage() {
    cat <<'EOF'
Usage: ./build.sh [options]

Downloads Ubiquiti's official UniFi Network 11.x release (verifying SHA-256),
extracts /usr/lib/unifi directly (no re-compression), and generates standalone
Docker, Compose, Proxmox LXC, and/or Debian (.deb) files.

Options:
  --list                      List available Ubiquiti releases and exit
  --source <auto|uos-deb|uos-installer>
                              Upstream source (default: auto; tries uos-deb13,
                              falls back to full UniFi OS Server ELF+ZIP)
  --version <ver>             Version to fetch (default: latest)
  --arch <amd64|arm64>        Target architecture (default: host arch)
  --input <path>              Use a local .deb or UniFi OS Server ELF+ZIP binary
  --output <dir>              Output directory (default: ./out)
  --deb                       Also build a standalone Debian .deb package
  --deb-only                  Only build the standalone Debian .deb package
  --no-cache                  Bypass local download/extraction cache
  -h, --help                  Show this help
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
        --source) SOURCE="$2"; shift 2 ;;
        --version) VERSION="$2"; shift 2 ;;
        --arch) ARCH="$2"; shift 2 ;;
        --input) INPUT_PATH="$2"; shift 2 ;;
        --output) OUT_DIR="$2"; shift 2 ;;
        --deb) BUILD_DEB=1; shift ;;
        --deb-only) BUILD_DEB=1; DEB_ONLY=1; shift ;;
        --no-cache) USE_CACHE=0; shift ;;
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
if [[ "$SOURCE" != "auto" && "$SOURCE" != "uos-deb" && "$SOURCE" != "uos-installer" ]]; then
    echo "Error: --source must be auto, uos-deb, or uos-installer (got: $SOURCE)" >&2
    exit 1
fi

query_deb_feed() {
    local mode="$1"
    local req_arch="$2"
    local req_ver="$3"
    local feed_json
    feed_json="$(curl -fsSL "$FW_DEB_API_URL")"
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
        print(f"uos-deb\t{ver}\t{arch}\t{sha[:16]}...\t{url}")
    sys.exit(0)

matches = [e for e in entries if e[1] == req_arch]
if req_ver != "latest":
    req_norm = norm_ver(req_ver)
    matches = [e for e in matches if e[0] == req_norm]

if not matches:
    sys.exit(2)

ver, arch, sha, url = matches[0]
print(f"uos-deb\t{ver}\t{sha}\t{url}")
' "$mode" "$req_arch" "$req_ver" <<<"$feed_json"
}

query_uos_feed() {
    local mode="$1"
    local req_arch="$2"
    local req_ver="$3"
    local feed_json
    feed_json="$(curl -fsSL "$FW_UOS_API_URL")"
    python3 -c '
import json, re, sys

mode, req_arch, req_ver = sys.argv[1], sys.argv[2], sys.argv[3]
data = json.load(sys.stdin)
items = data.get("_embedded", {}).get("firmware", [])

plat_map = {"linux-x64": "amd64", "linux-arm64": "arm64"}

def norm_ver(v):
    v = v.lstrip("v")
    m = re.match(r"(\d+\.\d+\.\d+)", v)
    return m.group(1) if m else v

def ver_key(v):
    return tuple(int(p) for p in re.findall(r"\d+", v))

entries = []
for item in items:
    plat = item.get("platform", "")
    arch = plat_map.get(plat)
    if not arch:
        continue
    url = item.get("_links", {}).get("data", {}).get("href", "")
    sha = item.get("sha256_checksum", "").strip().lower()
    ver = norm_ver(item.get("version", ""))
    if url and ver:
        entries.append((ver, arch, sha, url))

entries.sort(key=lambda e: (ver_key(e[0]), e[1]), reverse=True)

if mode == "list":
    for ver, arch, sha, url in entries:
        print(f"uos-installer\t{ver}\t{arch}\t{sha[:16]}...\t{url}")
    sys.exit(0)

matches = [e for e in entries if e[1] == req_arch]
if req_ver != "latest":
    req_norm = norm_ver(req_ver)
    matches = [e for e in matches if e[0] == req_norm]

if not matches:
    sys.exit(2)

ver, arch, sha, url = matches[0]
print(f"uos-installer\t{ver}\t{sha}\t{url}")
' "$mode" "$req_arch" "$req_ver" <<<"$feed_json"
}

if [[ "$LIST_ONLY" -eq 1 ]]; then
    if [[ "$SOURCE" == "uos-deb" || "$SOURCE" == "auto" ]]; then
        query_deb_feed "list" "$ARCH" "$VERSION" || true
    fi
    if [[ "$SOURCE" == "uos-installer" || "$SOURCE" == "auto" ]]; then
        query_uos_feed "list" "$ARCH" "$VERSION" || true
    fi
    exit 0
fi

mkdir -p "$OUT_DIR"
WORK_DIR="$(mktemp -d "${OUT_DIR%/}/.build-tmp.XXXXXX")"
trap 'rm -rf "$WORK_DIR"' EXIT

STAGING_ROOT="${WORK_DIR}/rootfs"
mkdir -p "$STAGING_ROOT"

DETECTED_VERSION=""
SOURCE_LABEL="Ubiquiti uos-deb13-${ARCH}"

decompress_stream() {
    local member="$1"
    case "$member" in
        *.xz)
            if command -v xz >/dev/null 2>&1; then
                xz -T0 -dc
            else
                cat
            fi
            ;;
        *.zst)
            zstd -T0 -dc
            ;;
        *.gz)
            if command -v pigz >/dev/null 2>&1; then
                pigz -dc
            else
                gzip -dc
            fi
            ;;
        *)
            cat
            ;;
    esac
}

extract_from_deb() {
    local deb_file="$1"
    local members data_member ctrl_member
    members="$(ar t "$deb_file")"
    data_member="$(printf '%s\n' "$members" | grep -m1 '^data\.tar')"
    ctrl_member="$(printf '%s\n' "$members" | grep -m1 '^control\.tar' || true)"

    if [[ -z "$data_member" ]]; then
        echo "Error: data.tar.* not found inside $deb_file" >&2
        exit 1
    fi

    if [[ -n "$ctrl_member" ]]; then
        DETECTED_VERSION="$(ar p "$deb_file" "$ctrl_member" \
            | decompress_stream "$ctrl_member" \
            | tar -xOf - ./control 2>/dev/null \
            | awk '/^Version:/ {print $2; exit}' \
            | sed -E 's/^v?([0-9]+\.[0-9]+\.[0-9]+).*/\1/' || true)"
    fi

    ar p "$deb_file" "$data_member" \
        | decompress_stream "$data_member" \
        | tar -xf - -C "$STAGING_ROOT" ./usr/lib/unifi 2>/dev/null \
        || ar p "$deb_file" "$data_member" \
            | decompress_stream "$data_member" \
            | tar -xf - -C "$STAGING_ROOT" usr/lib/unifi
}

extract_from_uos_elf_zip() {
    local bin_file="$1"
    DETECTED_VERSION="$(python3 - "$bin_file" "$STAGING_ROOT" <<'PY'
import json, os, re, shutil, sys, tarfile, zipfile

bin_path, out_root = sys.argv[1], sys.argv[2]

with open(bin_path, "rb") as f:
    f.seek(0, os.SEEK_END)
    size = f.tell()
    f.seek(max(0, size - 65558))
    if b"PK\x05\x06" not in f.read():
        raise RuntimeError("No ZIP footer found in input file")

with zipfile.ZipFile(bin_path, "r") as zf:
    tar_names = [n for n in zf.namelist() if n.endswith(".tar") or n.endswith(".tar.gz")]
    if not tar_names:
        raise RuntimeError("No container image tarball found inside UniFi OS Server binary")
    img_name = next((n for n in tar_names if "unifi-os" in n.lower()), tar_names[0])

    with zf.open(img_name, "r") as img_stream:
        with tarfile.open(fileobj=img_stream, mode="r:*") as outer:
            names = {m.name: m for m in outer.getmembers()}
            if "manifest.json" in names:
                manifest = json.load(outer.extractfile(names["manifest.json"]))
                layer_paths = [lp for lp in manifest[0].get("Layers", []) if lp in names]
            elif "index.json" in names:
                idx = json.load(outer.extractfile(names["index.json"]))
                dig = idx["manifests"][0]["digest"].split(":", 1)[1]
                man = json.load(outer.extractfile(names[f"blobs/sha256/{dig}"]))
                layer_paths = []
                for l in man.get("layers", []):
                    lp = f"blobs/sha256/{l['digest'].split(':', 1)[1]}"
                    if lp in names:
                        layer_paths.append(lp)
            else:
                raise RuntimeError("Unsupported OCI/Docker archive layout in UniFi OS Server binary")

            seen = set()
            whiteouts = set()
            detected_ver = ""

            for lp in reversed(layer_paths):
                layer_stream = outer.extractfile(names[lp])
                with tarfile.open(fileobj=layer_stream, mode="r:*") as lt:
                    for m in lt:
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
                                shutil.copyfileobj(src, dst, length=1024 * 1024)
                            os.chmod(dest, m.mode & 0o777)

print(detected_ver or "unknown")
PY
)"
}

clone_tree() {
    local src="$1"
    local dst="$2"
    cp -cR "$src" "$dst" 2>/dev/null \
        || cp -al "$src" "$dst" 2>/dev/null \
        || cp -a "$src" "$dst"
}

if [[ "$DEB_ONLY" -eq 1 && -z "$INPUT_PATH" ]]; then
    if [[ "$VERSION" == "latest" ]]; then
        RESOLVED_LINE="$(query_deb_feed "resolve" "$ARCH" "latest" 2>/dev/null || query_uos_feed "resolve" "$ARCH" "latest")"
        IFS=$'\t' read -r _ DETECTED_VERSION _ _ <<<"$RESOLVED_LINE"
    else
        DETECTED_VERSION="${VERSION#v}"
    fi
elif [[ -n "$INPUT_PATH" ]]; then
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
    RESOLVED_LINE=""
    if [[ "$SOURCE" == "uos-deb" ]]; then
        RESOLVED_LINE="$(query_deb_feed "resolve" "$ARCH" "$VERSION")"
    elif [[ "$SOURCE" == "uos-installer" ]]; then
        RESOLVED_LINE="$(query_uos_feed "resolve" "$ARCH" "$VERSION")"
    else
        if RESOLVED_LINE="$(query_deb_feed "resolve" "$ARCH" "$VERSION" 2>/dev/null)"; then
            :
        else
            echo "uos-deb13 feed unavailable for ${VERSION}; falling back to UniFi OS Server ELF+ZIP..."
            RESOLVED_LINE="$(query_uos_feed "resolve" "$ARCH" "$VERSION")"
        fi
    fi

    if [[ -z "$RESOLVED_LINE" ]]; then
        echo "Error: could not resolve Ubiquiti release for arch=${ARCH} version=${VERSION} source=${SOURCE}" >&2
        exit 1
    fi

    IFS=$'\t' read -r RESOLVED_KIND RESOLVED_VER EXPECTED_SHA DOWNLOAD_URL <<<"$RESOLVED_LINE"
    SOURCE_LABEL="Ubiquiti ${RESOLVED_KIND}-${ARCH} (${RESOLVED_VER})"
    EXTRACTED_CACHE="${CACHE_DIR}/unifi_${RESOLVED_KIND}_${RESOLVED_VER}_${ARCH}_${EXPECTED_SHA:0:12}"

    if [[ "$USE_CACHE" -eq 1 && -n "$EXPECTED_SHA" && -f "${EXTRACTED_CACHE}/.sha256" && "$(cat "${EXTRACTED_CACHE}/.sha256")" == "$EXPECTED_SHA" ]]; then
        echo "Using cached extracted payload (SHA-256 verified): ${EXTRACTED_CACHE}"
        mkdir -p "${STAGING_ROOT}/usr/lib"
        clone_tree "${EXTRACTED_CACHE}/unifi" "${STAGING_ROOT}/usr/lib/unifi"
        DETECTED_VERSION="$(cat "${EXTRACTED_CACHE}/.version" 2>/dev/null || echo "$RESOLVED_VER")"
    else
        DL_FILE="${WORK_DIR}/upstream_${RESOLVED_KIND}_${RESOLVED_VER}_${ARCH}"
        echo "Downloading ${SOURCE_LABEL}..."
        curl -fsSL -o "$DL_FILE" "$DOWNLOAD_URL"

        if [[ -n "$EXPECTED_SHA" ]]; then
            ACTUAL_SHA="$(sha256_file "$DL_FILE")"
            if [[ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]]; then
                echo "Error: SHA-256 mismatch!" >&2
                echo "  expected: $EXPECTED_SHA" >&2
                echo "  actual:   $ACTUAL_SHA" >&2
                exit 1
            fi
            echo "SHA-256 verified: ${ACTUAL_SHA}"
        fi

        if [[ "$RESOLVED_KIND" == "uos-deb" ]]; then
            extract_from_deb "$DL_FILE"
        else
            extract_from_uos_elf_zip "$DL_FILE"
        fi

        if [[ -z "$DETECTED_VERSION" || "$DETECTED_VERSION" == "unknown" ]]; then
            DETECTED_VERSION="$RESOLVED_VER"
        fi

        if [[ "$USE_CACHE" -eq 1 && -n "$EXPECTED_SHA" && -f "${STAGING_ROOT}/usr/lib/unifi/lib/ace.jar" ]]; then
            mkdir -p "$CACHE_DIR"
            rm -rf "$EXTRACTED_CACHE"
            mkdir -p "$EXTRACTED_CACHE"
            clone_tree "${STAGING_ROOT}/usr/lib/unifi" "${EXTRACTED_CACHE}/unifi"
            printf '%s\n' "$EXPECTED_SHA" > "${EXTRACTED_CACHE}/.sha256"
            printf '%s\n' "$DETECTED_VERSION" > "${EXTRACTED_CACHE}/.version"
        fi
    fi
fi

if [[ "$DEB_ONLY" -eq 0 && ! -f "${STAGING_ROOT}/usr/lib/unifi/lib/ace.jar" ]]; then
    echo "Error: /usr/lib/unifi/lib/ace.jar not found after extraction" >&2
    exit 1
fi

if [[ -z "$DETECTED_VERSION" || "$DETECTED_VERSION" == "unknown" ]]; then
    DETECTED_VERSION="${VERSION#v}"
fi
if [[ "$DETECTED_VERSION" == "latest" ]]; then
    DETECTED_VERSION="11.0.0"
fi

if [[ "$DEB_ONLY" -eq 0 ]]; then
    echo "Extracted UniFi Network ${DETECTED_VERSION} from ${SOURCE_LABEL}"
fi

if [[ "$BUILD_DEB" -eq 1 ]]; then
    if ! command -v dpkg-deb >/dev/null 2>&1; then
        echo "Error: dpkg-deb is required to build .deb packages (run on Debian/Ubuntu or GitHub Actions)" >&2
        exit 1
    fi
    PKG_ROOT="${WORK_DIR}/deb_pkg"
    mkdir -p "${PKG_ROOT}/DEBIAN" \
             "${PKG_ROOT}/etc/unifi-network-controller" \
             "${PKG_ROOT}/usr/lib/unifi-network-controller" \
             "${PKG_ROOT}/usr/local/bin" \
             "${PKG_ROOT}/lib/systemd/system" \
             "${PKG_ROOT}/usr/share/doc/unifi-network-controller"

    printf '%s\n' "${DETECTED_VERSION}" > "${PKG_ROOT}/etc/unifi-network-controller/version"
    cp "${SCRIPT_DIR}/templates/fetch-unifi.sh" "${PKG_ROOT}/usr/lib/unifi-network-controller/fetch-unifi.sh"
    chmod 0755 "${PKG_ROOT}/usr/lib/unifi-network-controller/fetch-unifi.sh"
    cp "${SCRIPT_DIR}/templates/docker-entrypoint.sh" "${PKG_ROOT}/usr/local/bin/unifi-network-run"
    chmod 0755 "${PKG_ROOT}/usr/local/bin/unifi-network-run"
    cp "${SCRIPT_DIR}/templates/deb/unifi-network.service" "${PKG_ROOT}/lib/systemd/system/unifi-network.service"
    chmod 0644 "${PKG_ROOT}/lib/systemd/system/unifi-network.service"
    cp "${SCRIPT_DIR}/NOTICE" "${PKG_ROOT}/usr/share/doc/unifi-network-controller/NOTICE"
    cp "${SCRIPT_DIR}/LICENSE" "${PKG_ROOT}/usr/share/doc/unifi-network-controller/LICENSE"
    cp "${SCRIPT_DIR}/templates/deb/postinst" "${PKG_ROOT}/DEBIAN/postinst"
    cp "${SCRIPT_DIR}/templates/deb/prerm" "${PKG_ROOT}/DEBIAN/prerm"
    cp "${SCRIPT_DIR}/templates/deb/postrm" "${PKG_ROOT}/DEBIAN/postrm"
    chmod 0755 "${PKG_ROOT}/DEBIAN/postinst" "${PKG_ROOT}/DEBIAN/prerm" "${PKG_ROOT}/DEBIAN/postrm"

    INSTALLED_KB="$(du -sk "${PKG_ROOT}/usr" | awk '{print $1}')"
    cat > "${PKG_ROOT}/DEBIAN/control" <<EOF
Package: unifi-network-controller
Version: ${DETECTED_VERSION}
Section: contrib/net
Priority: optional
Architecture: all
Installed-Size: ${INSTALLED_KB}
Maintainer: cwmoriarty <https://github.com/cwmoriarty/unifi-network-controller>
Depends: ca-certificates, curl, binutils, libcap2, postgresql, python3, xz-utils
Recommends: temurin-25-jre | openjdk-25-jre-headless, mongodb-org-server
Description: Standalone UniFi Network Controller ${DETECTED_VERSION} (fetch-on-install)
 Downloads and SHA-256-verifies Ubiquiti's official UniFi Network release
 directly from Ubiquiti during installation (no Ubiquiti binaries redistributed).
 Configures an isolated PostgreSQL 5434 cluster and standalone systemd unit.
EOF

    DEB_OUT="${OUT_DIR}/unifi-network-controller_${DETECTED_VERSION}_all.deb"
    dpkg-deb -Zgzip -z9 --root-owner-group --build "${PKG_ROOT}" "${DEB_OUT}"
    echo "Built fetch-on-install Debian package (zero Ubiquiti binaries): ${DEB_OUT}"
fi

if [[ "$DEB_ONLY" -eq 0 ]]; then
    rm -rf "${OUT_DIR}/unifi"
    mv "${STAGING_ROOT}/usr/lib/unifi" "${OUT_DIR}/unifi"

    cp "${SCRIPT_DIR}/templates/Dockerfile" "${OUT_DIR}/Dockerfile"
    cp "${SCRIPT_DIR}/templates/docker-entrypoint.sh" "${OUT_DIR}/docker-entrypoint.sh"
    chmod 0755 "${OUT_DIR}/docker-entrypoint.sh"

    sed -e "s|__UNIFI_VERSION__|${DETECTED_VERSION}|g" \
        "${SCRIPT_DIR}/templates/docker-compose.yml" > "${OUT_DIR}/docker-compose.yml"

    sed -e "s|__UNIFI_VERSION__|${DETECTED_VERSION}|g" \
        "${SCRIPT_DIR}/templates/proxmox-create-lxc.sh" > "${OUT_DIR}/proxmox-create-lxc.sh"
    chmod 0755 "${OUT_DIR}/proxmox-create-lxc.sh"

    echo "Generated Docker, Compose, and Proxmox LXC files in ${OUT_DIR}"
fi
