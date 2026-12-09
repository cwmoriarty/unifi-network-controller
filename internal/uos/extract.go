package uos

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const unifiPrefix = "usr/lib/unifi"

var (
	filenameVerRe = regexp.MustCompile(`(?:^|[-_v])(\d+\.\d+\.\d+)(?:[-_.]|$)`)
	javaMajorRe   = regexp.MustCompile(`(?:temurin|openjdk|jdk|java)-?(\d+)`)
	skipPaths     = map[string]bool{
		"usr/lib/unifi/data": true,
		"usr/lib/unifi/logs": true,
		"usr/lib/unifi/run":  true,
	}
)

type NetworkInfo struct {
	SourcePath        string   `json:"source"`
	UOSVersion        string   `json:"uos_version"`
	NetworkVersion    string   `json:"network_version"`
	NetworkDebVersion string   `json:"network_deb_version"`
	JavaMajor         int      `json:"java_major"`
	Arch              string   `json:"arch"`
	LayerBlobs        []string `json:"-"`
}

type dockerManifestEntry struct {
	Config   string   `json:"Config"`
	RepoTags []string `json:"RepoTags"`
	Layers   []string `json:"Layers"`
}

type ociConfig struct {
	Architecture string `json:"architecture"`
}

func normTarPath(p string) string {
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	p = strings.TrimLeft(p, "/")
	p = strings.TrimRight(p, "/")
	return p
}

func inferUOSVersion(filePath, override string) string {
	if override != "" && override != "latest" {
		return strings.TrimPrefix(override, "v")
	}
	if m := filenameVerRe.FindStringSubmatch(filepath.Base(filePath)); len(m) == 2 {
		return m[1]
	}
	return "unknown"
}

func parseDpkgStatus(text string) (netVer, netDebVer string, javaMajor int, err error) {
	javaMajor = 25
	for _, stanza := range strings.Split(text, "\n\n") {
		fields := map[string]string{}
		for _, line := range strings.Split(stanza, "\n") {
			if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				continue
			}
			k, v, ok := strings.Cut(line, ":")
			if ok {
				fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		pkg := fields["Package"]
		if pkg == "unifi" {
			netDebVer = fields["Version"]
			if m := javaMajorRe.FindStringSubmatch(fields["Depends"]); len(m) == 2 {
				if v, convErr := strconv.Atoi(m[1]); convErr == nil {
					javaMajor = v
				}
			}
		} else if (strings.HasPrefix(pkg, "temurin-") || strings.HasPrefix(pkg, "openjdk-")) && strings.Contains(pkg, "jre") {
			if netDebVer == "" {
				if m := javaMajorRe.FindStringSubmatch(pkg); len(m) == 2 {
					if v, convErr := strconv.Atoi(m[1]); convErr == nil {
						javaMajor = v
					}
				}
			}
		}
	}
	if netDebVer == "" {
		return "", "", 0, errors.New("package 'unifi' not found in installer dpkg status")
	}
	clean := netDebVer
	if idx := strings.IndexByte(clean, '-'); idx >= 0 {
		clean = clean[:idx]
	}
	if idx := strings.LastIndexByte(clean, ':'); idx >= 0 {
		clean = clean[idx+1:]
	}
	return clean, netDebVer, javaMajor, nil
}

func openELFZip(uosBinaryPath string) (*os.File, *zip.Reader, error) {
	f, err := os.Open(uosBinaryPath)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("%s does not contain a valid UniFi OS Server ZIP payload: %w", uosBinaryPath, err)
	}
	return f, zr, nil
}

func readDpkgFromZip(zr *zip.Reader) (string, error) {
	for _, zf := range zr.File {
		if strings.HasSuffix(zf.Name, ".dpkg.status") {
			rc, err := zf.Open()
			if err != nil {
				return "", err
			}
			data, rerr := io.ReadAll(rc)
			rc.Close()
			if rerr != nil {
				return "", rerr
			}
			return string(data), nil
		}
	}
	return "", errors.New("installer ZIP does not contain a *.dpkg.status file")
}

func findZipEntry(zr *zip.Reader, name string) (*zip.File, error) {
	for _, zf := range zr.File {
		if zf.Name == name {
			return zf, nil
		}
	}
	return nil, fmt.Errorf("installer ZIP is missing %q", name)
}

func parseManifestAndArchFromTar(r io.Reader) (arch string, layers []string, err error) {
	small := map[string][]byte{}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", nil, err
		}
		if hdr.Typeflag == tar.TypeReg && hdr.Size <= 262144 && (hdr.Name == "manifest.json" || strings.HasPrefix(hdr.Name, "blobs/sha256/")) {
			data, rerr := io.ReadAll(tr)
			if rerr != nil {
				return "", nil, rerr
			}
			small[hdr.Name] = data
		}
	}
	rawManifest, ok := small["manifest.json"]
	if !ok {
		return "", nil, errors.New("image.tar is missing manifest.json")
	}
	var entries []dockerManifestEntry
	if err := json.Unmarshal(rawManifest, &entries); err != nil || len(entries) == 0 {
		return "", nil, errors.New("invalid manifest.json inside image.tar")
	}
	rawCfg, ok := small[entries[0].Config]
	if !ok {
		return "", nil, fmt.Errorf("image.tar is missing config %s", entries[0].Config)
	}
	var cfg ociConfig
	if err := json.Unmarshal(rawCfg, &cfg); err != nil {
		return "", nil, err
	}
	if cfg.Architecture == "" {
		cfg.Architecture = "amd64"
	}
	return cfg.Architecture, entries[0].Layers, nil
}

func InspectUOSNetwork(uosBinaryPath, uosVersionOverride string) (NetworkInfo, error) {
	if isDebFile(uosBinaryPath) {
		return inspectDeb(uosBinaryPath)
	}
	f, zr, err := openELFZip(uosBinaryPath)
	if err != nil {
		return NetworkInfo{}, err
	}
	defer f.Close()

	dpkgText, err := readDpkgFromZip(zr)
	if err != nil {
		return NetworkInfo{}, err
	}
	netVer, netDebVer, javaMajor, err := parseDpkgStatus(dpkgText)
	if err != nil {
		return NetworkInfo{}, err
	}
	imgEntry, err := findZipEntry(zr, "image.tar")
	if err != nil {
		return NetworkInfo{}, err
	}
	rc, err := imgEntry.Open()
	if err != nil {
		return NetworkInfo{}, err
	}
	defer rc.Close()
	arch, layers, err := parseManifestAndArchFromTar(rc)
	if err != nil {
		return NetworkInfo{}, err
	}
	return NetworkInfo{
		SourcePath:        uosBinaryPath,
		UOSVersion:        inferUOSVersion(uosBinaryPath, uosVersionOverride),
		NetworkVersion:    netVer,
		NetworkDebVersion: netDebVer,
		JavaMajor:         javaMajor,
		Arch:              arch,
		LayerBlobs:        layers,
	}, nil
}

func ExtractNetworkPayload(uosBinaryPath, outDir, uosVersionOverride string) (NetworkInfo, string, error) {
	if isDebFile(uosBinaryPath) {
		return extractFromDeb(uosBinaryPath, outDir)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return NetworkInfo{}, "", err
	}
	workDir, err := os.MkdirTemp("", "unifi-net-extract-*")
	if err != nil {
		return NetworkInfo{}, "", err
	}
	defer os.RemoveAll(workDir)

	f, zr, err := openELFZip(uosBinaryPath)
	if err != nil {
		return NetworkInfo{}, "", err
	}
	dpkgText, err := readDpkgFromZip(zr)
	if err != nil {
		f.Close()
		return NetworkInfo{}, "", err
	}
	netVer, netDebVer, javaMajor, err := parseDpkgStatus(dpkgText)
	if err != nil {
		f.Close()
		return NetworkInfo{}, "", err
	}
	imgEntry, err := findZipEntry(zr, "image.tar")
	if err != nil {
		f.Close()
		return NetworkInfo{}, "", err
	}

	// Stream image.tar once, saving manifest/config + layer blobs to workDir.
	rc, err := imgEntry.Open()
	if err != nil {
		f.Close()
		return NetworkInfo{}, "", err
	}
	small := map[string][]byte{}
	blobFiles := map[string]string{}
	tr := tar.NewReader(rc)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			rc.Close()
			f.Close()
			return NetworkInfo{}, "", err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if hdr.Name == "manifest.json" || (strings.HasPrefix(hdr.Name, "blobs/sha256/") && hdr.Size <= 262144) {
			data, rerr := io.ReadAll(tr)
			if rerr != nil {
				rc.Close()
				f.Close()
				return NetworkInfo{}, "", rerr
			}
			small[hdr.Name] = data
		} else if strings.HasPrefix(hdr.Name, "blobs/sha256/") {
			dstPath := filepath.Join(workDir, filepath.Base(hdr.Name)+".tar.gz")
			outF, cerr := os.Create(dstPath)
			if cerr != nil {
				rc.Close()
				f.Close()
				return NetworkInfo{}, "", cerr
			}
			_, cerr = io.Copy(outF, tr)
			outF.Close()
			if cerr != nil {
				rc.Close()
				f.Close()
				return NetworkInfo{}, "", cerr
			}
			blobFiles[hdr.Name] = dstPath
		}
	}
	rc.Close()
	f.Close()

	var entries []dockerManifestEntry
	if err := json.Unmarshal(small["manifest.json"], &entries); err != nil || len(entries) == 0 {
		return NetworkInfo{}, "", errors.New("invalid manifest.json inside image.tar")
	}
	var cfg ociConfig
	if err := json.Unmarshal(small[entries[0].Config], &cfg); err != nil {
		return NetworkInfo{}, "", err
	}
	if cfg.Architecture == "" {
		cfg.Architecture = "amd64"
	}

	// Resolve layer files in manifest.json order (handles small layers saved in memory too).
	layerPaths := make([]string, 0, len(entries[0].Layers))
	for i, blobName := range entries[0].Layers {
		if p, ok := blobFiles[blobName]; ok {
			layerPaths = append(layerPaths, p)
			continue
		}
		if raw, ok := small[blobName]; ok {
			p := filepath.Join(workDir, fmt.Sprintf("small_layer_%d.tar.gz", i))
			if err := os.WriteFile(p, raw, 0o600); err != nil {
				return NetworkInfo{}, "", err
			}
			layerPaths = append(layerPaths, p)
			continue
		}
		return NetworkInfo{}, "", fmt.Errorf("missing layer blob %s in image.tar", blobName)
	}

	// Pass 1: determine winning layer per path under usr/lib/unifi after OCI whiteouts.
	winner := map[string]int{}
	for idx, lp := range layerPaths {
		if err := walkGzTar(lp, func(hdr *tar.Header, _ io.Reader) error {
			p := normTarPath(hdr.Name)
			if p != unifiPrefix && !strings.HasPrefix(p, unifiPrefix+"/") {
				return nil
			}
			parent := path.Dir(p)
			base := path.Base(p)
			if base == ".wh..wh..opq" {
				prefix := parent + "/"
				for k := range winner {
					if strings.HasPrefix(k, prefix) {
						delete(winner, k)
					}
				}
				return nil
			}
			if strings.HasPrefix(base, ".wh.") {
				target := parent + "/" + strings.TrimPrefix(base, ".wh.")
				delete(winner, target)
				for k := range winner {
					if strings.HasPrefix(k, target+"/") {
						delete(winner, k)
					}
				}
				return nil
			}
			if skipPaths[p] {
				delete(winner, p)
				return nil
			}
			winner[p] = idx
			return nil
		}); err != nil {
			return NetworkInfo{}, "", err
		}
	}

	uosVer := inferUOSVersion(uosBinaryPath, uosVersionOverride)
	outTarPath := filepath.Join(outDir, fmt.Sprintf("unifi-network-%s-from-uos-%s.tar.gz", netVer, uosVer))
	outFile, err := os.Create(outTarPath)
	if err != nil {
		return NetworkInfo{}, "", err
	}
	gw := gzip.NewWriter(outFile)
	tw := tar.NewWriter(gw)

	// Pass 2: emit only winning entries under usr/lib/unifi.
	for idx, lp := range layerPaths {
		if err := walkGzTar(lp, func(hdr *tar.Header, body io.Reader) error {
			p := normTarPath(hdr.Name)
			if w, ok := winner[p]; !ok || w != idx {
				return nil
			}
			nh := *hdr
			nh.Name = p
			nh.Uid = 0
			nh.Gid = 0
			nh.Uname = "root"
			nh.Gname = "root"
			if nh.Typeflag == tar.TypeLink {
				nh.Linkname = normTarPath(nh.Linkname)
			}
			if err := tw.WriteHeader(&nh); err != nil {
				return err
			}
			if nh.Typeflag == tar.TypeReg && nh.Size > 0 {
				if _, err := io.Copy(tw, body); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			tw.Close()
			gw.Close()
			outFile.Close()
			os.Remove(outTarPath)
			return NetworkInfo{}, "", err
		}
	}

	if err := tw.Close(); err != nil {
		gw.Close()
		outFile.Close()
		return NetworkInfo{}, "", err
	}
	if err := gw.Close(); err != nil {
		outFile.Close()
		return NetworkInfo{}, "", err
	}
	if err := outFile.Close(); err != nil {
		return NetworkInfo{}, "", err
	}

	info := NetworkInfo{
		SourcePath:        uosBinaryPath,
		UOSVersion:        uosVer,
		NetworkVersion:    netVer,
		NetworkDebVersion: netDebVer,
		JavaMajor:         javaMajor,
		Arch:              cfg.Architecture,
		LayerBlobs:        entries[0].Layers,
	}
	return info, outTarPath, nil
}

func walkGzTar(gzPath string, fn func(*tar.Header, io.Reader) error) error {
	f, err := os.Open(gzPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := fn(hdr, tr); err != nil {
			return err
		}
	}
}
