#!/usr/bin/env bash
set -euo pipefail

# Downloads Ubiquiti's official UniFi Network 11.x package directly from Ubiquiti
# (verifying Ubiquiti's published SHA-256 checksum) and extracts /usr/lib/unifi
# into TARGET_DIR (default: /usr/lib/unifi).
#
# Automatically tries Ubiquiti's uos-deb13 feed first and falls back to the full
# UniFi OS Server ELF+ZIP installer if needed.

FW_DEB_API_URL="${UNIFI_FW_API_URL:-https://fw-update.ui.com/api/firmware-latest?filter=eq~~product~~unifi}"
FW_UOS_API_URL="${UNIFI_UOS_API_URL:-https://fw-update.ui.com/api/firmware-latest?filter=eq~~product~~unifi-os-server}"

VERSION="${UNIFI_VERSION:-latest}"
ARCH="${UNIFI_ARCH:-}"
TARGET_DIR="${UNIFI_TARGET_DIR:-/usr/lib/unifi}"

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

if [[ -z "$ARCH" ]]; then
    ARCH="$(detect_arch)"
fi

query_feed() {
    local kind="$1"
    local url="$2"
    local req_arch="$3"
    local req_ver="$4"
    local feed_json
    feed_json="$(curl -fsSL "$url")"
    python3 -c '
import json, re, sys

kind, req_arch, req_ver = sys.argv[1], sys.argv[2], sys.argv[3]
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
    if kind == "uos-deb":
        if not plat.startswith("uos-deb13-"):
            continue
        arch = plat.split("uos-deb13-", 1)[1]
    else:
        arch = plat_map.get(plat)
        if not arch:
            continue
    dl = item.get("_links", {}).get("data", {}).get("href", "")
    sha = item.get("sha256_checksum", "").strip().lower()
    ver = norm_ver(item.get("version", ""))
    if dl and ver:
        entries.append((ver, arch, sha, dl))

entries.sort(key=lambda e: (ver_key(e[0]), e[1]), reverse=True)
matches = [e for e in entries if e[1] == req_arch]
if req_ver != "latest":
    req_norm = norm_ver(req_ver)
    exact = [e for e in matches if e[0] == req_norm]
    if exact:
        matches = exact
    else:
        # Upstream rotated the pinned version; fall back to latest available in feed
        print(f"Note: requested version {req_ver} not in live feed; using latest {matches[0][0]}", file=sys.stderr) if matches else None

if not matches:
    sys.exit(2)

ver, arch, sha, dl = matches[0]
print(f"{kind}\t{ver}\t{sha}\t{dl}")
' "$kind" "$req_arch" "$req_ver" <<<"$feed_json"
}

RESOLVED_LINE=""
if RESOLVED_LINE="$(query_feed "uos-deb" "$FW_DEB_API_URL" "$ARCH" "$VERSION" 2>/dev/null)"; then
    :
else
    echo "uos-deb13 feed unavailable; falling back to UniFi OS Server ELF+ZIP..." >&2
    RESOLVED_LINE="$(query_feed "uos-installer" "$FW_UOS_API_URL" "$ARCH" "$VERSION")"
fi

IFS=$'\t' read -r KIND RESOLVED_VER EXPECTED_SHA DOWNLOAD_URL <<<"$RESOLVED_LINE"

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

DL_FILE="${WORK_DIR}/ubiquiti_payload"
echo "Downloading UniFi Network ${RESOLVED_VER} (${ARCH}) directly from Ubiquiti..."
curl -fsSL -o "$DL_FILE" "$DOWNLOAD_URL"

if [[ -n "$EXPECTED_SHA" ]]; then
    ACTUAL_SHA="$(sha256_file "$DL_FILE")"
    if [[ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]]; then
        echo "Error: SHA-256 mismatch for Ubiquiti payload!" >&2
        echo "  expected: $EXPECTED_SHA" >&2
        echo "  actual:   $ACTUAL_SHA" >&2
        exit 1
    fi
    echo "SHA-256 verified: ${ACTUAL_SHA}"
fi

STAGE="${WORK_DIR}/stage"
mkdir -p "$STAGE"

if [[ "$KIND" == "uos-deb" ]]; then
    DATA_MEMBER="$(ar t "$DL_FILE" | grep -m1 '^data\.tar')"
    decompress() {
        case "$1" in
            *.xz) xz -T0 -dc ;;
            *.zst) zstd -T0 -dc ;;
            *.gz) gzip -dc ;;
            *) cat ;;
        esac
    }
    ar p "$DL_FILE" "$DATA_MEMBER" | decompress "$DATA_MEMBER" | tar -xf - -C "$STAGE" ./usr/lib/unifi 2>/dev/null \
        || ar p "$DL_FILE" "$DATA_MEMBER" | decompress "$DATA_MEMBER" | tar -xf - -C "$STAGE" usr/lib/unifi
else
    python3 - "$DL_FILE" "$STAGE" <<'PY'
import json, os, shutil, sys, tarfile, zipfile

bin_path, out_root = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(bin_path, "r") as zf:
    tar_names = [n for n in zf.namelist() if n.endswith(".tar") or n.endswith(".tar.gz")]
    img_name = next((n for n in tar_names if "unifi-os" in n.lower()), tar_names[0])
    with zf.open(img_name, "r") as img_stream:
        with tarfile.open(fileobj=img_stream, mode="r:*") as outer:
            names = {m.name: m for m in outer.getmembers()}
            if "manifest.json" in names:
                manifest = json.load(outer.extractfile(names["manifest.json"]))
                layer_paths = [lp for lp in manifest[0].get("Layers", []) if lp in names]
            else:
                idx = json.load(outer.extractfile(names["index.json"]))
                dig = idx["manifests"][0]["digest"].split(":", 1)[1]
                man = json.load(outer.extractfile(names[f"blobs/sha256/{dig}"]))
                layer_paths = [f"blobs/sha256/{l['digest'].split(':', 1)[1]}" for l in man.get("layers", []) if f"blobs/sha256/{l['digest'].split(':', 1)[1]}" in names]
            seen, whiteouts = set(), set()
            for lp in reversed(layer_paths):
                with tarfile.open(fileobj=outer.extractfile(names[lp]), mode="r:*") as lt:
                    for m in lt:
                        rel = m.name.lstrip("./")
                        if not (rel == "usr/lib/unifi" or rel.startswith("usr/lib/unifi/")):
                            continue
                        base, parent = os.path.basename(rel), os.path.dirname(rel)
                        if base == ".wh..wh..opq":
                            whiteouts.add(parent); continue
                        if base.startswith(".wh."):
                            whiteouts.add(os.path.join(parent, base[4:])); continue
                        if any(rel == w or rel.startswith(w + "/") for w in whiteouts) or rel in seen:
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
PY
fi

if [[ ! -f "${STAGE}/usr/lib/unifi/lib/ace.jar" ]]; then
    echo "Error: /usr/lib/unifi/lib/ace.jar not found after extraction" >&2
    exit 1
fi

# Preserve existing data/logs/run directories on upgrade
mkdir -p "$TARGET_DIR" "${TARGET_DIR}/data" "${TARGET_DIR}/logs" "${TARGET_DIR}/run"
for entry in "${STAGE}/usr/lib/unifi"/*; do
    name="$(basename "$entry")"
    case "$name" in
        data|logs|run) continue ;;
    esac
    rm -rf "${TARGET_DIR:?}/${name}"
    mv "$entry" "${TARGET_DIR}/${name}"
done

echo "Installed UniFi Network ${RESOLVED_VER} into ${TARGET_DIR}"
