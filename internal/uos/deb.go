package uos

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

const UnifiAppFeedURL = "https://fw-update.ui.com/api/firmware-latest?filter=eq~~product~~unifi"

var PinnedAppReleases = []Release{
	{
		Version:  "11.1.61",
		Arch:     "amd64",
		URL:      "https://fw-download.ubnt.com/data/unifi/80d2-uos-deb13-amd64-11.1.61-38169-1-8703feb2-9c14-5685-8c5f-6e306d29d752.deb",
		Filename: "80d2-uos-deb13-amd64-11.1.61-38169-1-8703feb2-9c14-5685-8c5f-6e306d29d752.deb",
		SHA256:   "3f83b641128fac9f8ef7516ad2d42cb7d329a5b88ce7cba7689bb0fd733ba1c2",
	},
	{
		Version:  "11.1.61",
		Arch:     "arm64",
		URL:      "https://fw-download.ubnt.com/data/unifi/d53b-uos-deb13-arm64-11.1.61-38169-1-85fe95bf-3fac-5771-a2d2-eec31f63b656.deb",
		Filename: "d53b-uos-deb13-arm64-11.1.61-38169-1-85fe95bf-3fac-5771-a2d2-eec31f63b656.deb",
		SHA256:   "3f83b641128fac9f8ef7516ad2d42cb7d329a5b88ce7cba7689bb0fd733ba1c2",
	},
}

type fwAPIResponse struct {
	Embedded struct {
		Firmware []struct {
			Version        string `json:"version"`
			Channel        string `json:"channel"`
			Platform       string `json:"platform"`
			SHA256Checksum string `json:"sha256_checksum"`
			Links          struct {
				Data struct {
					Href string `json:"href"`
				} `json:"data"`
			} `json:"_links"`
		} `json:"firmware"`
	} `json:"_embedded"`
}

func ParseUnifiAppAPI(rawJSON string) ([]Release, error) {
	var parsed fwAPIResponse
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return nil, err
	}
	var out []Release
	for _, fw := range parsed.Embedded.Firmware {
		arch := ""
		if strings.HasSuffix(fw.Platform, "-amd64") {
			arch = "amd64"
		} else if strings.HasSuffix(fw.Platform, "-arm64") {
			arch = "arm64"
		} else {
			continue
		}
		ver := strings.TrimPrefix(fw.Version, "v")
		if idx := strings.IndexByte(ver, '-'); idx >= 0 {
			ver = ver[:idx]
		}
		parts := strings.Split(fw.Links.Data.Href, "/")
		out = append(out, Release{
			Version:  ver,
			Arch:     arch,
			URL:      fw.Links.Data.Href,
			Filename: parts[len(parts)-1],
			SHA256:   strings.ToLower(strings.TrimSpace(fw.SHA256Checksum)),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if c := compareSemver(out[i].Version, out[j].Version); c != 0 {
			return c > 0
		}
		return out[i].Arch > out[j].Arch
	})
	return out, nil
}

func FetchUnifiAppFeed() (string, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(http.MethodGet, UnifiAppFeedURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", BrowserUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s returned HTTP %d", UnifiAppFeedURL, resp.StatusCode)
	}
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func ListUnifiAppReleases(fetcher func() (string, error)) []Release {
	if fetcher == nil {
		fetcher = FetchUnifiAppFeed
	}
	merged := map[string]Release{}
	for _, r := range PinnedAppReleases {
		merged[r.Version+"|"+r.Arch] = r
	}
	if raw, err := fetcher(); err == nil {
		if rels, perr := ParseUnifiAppAPI(raw); perr == nil {
			for _, r := range rels {
				merged[r.Version+"|"+r.Arch] = r
			}
		}
	}
	out := make([]Release, 0, len(merged))
	for _, r := range merged {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if c := compareSemver(out[i].Version, out[j].Version); c != 0 {
			return c > 0
		}
		return out[i].Arch > out[j].Arch
	})
	return out
}

func ResolveUnifiAppRelease(version, arch string, fetcher func() (string, error)) (Release, error) {
	normArch, err := NormalizeArch(arch)
	if err != nil {
		return Release{}, err
	}
	target := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if target == "" {
		target = "latest"
	}
	all := ListUnifiAppReleases(fetcher)
	var candidates []Release
	for _, r := range all {
		if r.Arch == normArch {
			candidates = append(candidates, r)
		}
	}
	if len(candidates) == 0 {
		return Release{}, fmt.Errorf("no UniFi OS Network releases found for %s", normArch)
	}
	if target == "latest" {
		return candidates[0], nil
	}
	for _, r := range candidates {
		if r.Version == target {
			return r, nil
		}
	}
	return Release{}, fmt.Errorf("UniFi OS Network %q for %s not found", version, normArch)
}

func isDebFile(filePath string) bool {
	f, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [8]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return string(magic[:]) == "!<arch>\n"
}

func walkDebAr(debPath string, fn func(name string, body io.Reader) error) error {
	f, err := os.Open(debPath)
	if err != nil {
		return err
	}
	defer f.Close()
	var magic [8]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return err
	}
	if string(magic[:]) != "!<arch>\n" {
		return fmt.Errorf("%s is not a valid Debian ar archive", debPath)
	}
	for {
		var hdr [60]byte
		_, err := io.ReadFull(f, hdr[:])
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimRight(strings.TrimSpace(string(hdr[0:16])), "/")
		sizeStr := strings.TrimSpace(string(hdr[48:58]))
		size, err := strconv.ParseInt(sizeStr, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid ar member size %q: %w", sizeStr, err)
		}
		lr := io.LimitReader(f, size)
		if err := fn(name, lr); err != nil {
			return err
		}
		// Drain unread bytes of this member + 1-byte even alignment padding.
		if _, err := io.Copy(io.Discard, lr); err != nil {
			return err
		}
		if size%2 == 1 {
			var pad [1]byte
			_, _ = io.ReadFull(f, pad[:])
		}
	}
}

func openCompressedTar(memberName string, r io.Reader) (*tar.Reader, func(), error) {
	switch {
	case strings.HasSuffix(memberName, ".gz"):
		gr, err := gzip.NewReader(r)
		if err != nil {
			return nil, nil, err
		}
		return tar.NewReader(gr), func() { gr.Close() }, nil
	case strings.HasSuffix(memberName, ".xz"):
		xr, err := xz.NewReader(r)
		if err != nil {
			return nil, nil, err
		}
		return tar.NewReader(xr), func() {}, nil
	case strings.HasSuffix(memberName, ".tar"):
		return tar.NewReader(r), func() {}, nil
	default:
		return nil, nil, fmt.Errorf("unsupported deb tar compression: %s", memberName)
	}
}

func inspectDeb(debPath string) (NetworkInfo, error) {
	var controlText string
	err := walkDebAr(debPath, func(name string, body io.Reader) error {
		if !strings.HasPrefix(name, "control.tar") {
			return nil
		}
		tr, cleanup, err := openCompressedTar(name, body)
		if err != nil {
			return err
		}
		defer cleanup()
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			if normTarPath(hdr.Name) == "control" {
				b, rerr := io.ReadAll(tr)
				if rerr != nil {
					return rerr
				}
				controlText = string(b)
				break
			}
		}
		return nil
	})
	if err != nil {
		return NetworkInfo{}, err
	}
	if controlText == "" {
		return NetworkInfo{}, errors.New("deb archive is missing control file")
	}
	netVer, netDebVer, javaMajor, err := parseDpkgStatus(controlText)
	if err != nil {
		return NetworkInfo{}, err
	}
	arch := "amd64"
	if strings.Contains(filepath.Base(debPath), "arm64") {
		arch = "arm64"
	}
	return NetworkInfo{
		SourcePath:        debPath,
		UOSVersion:        "uos-deb13",
		NetworkVersion:    netVer,
		NetworkDebVersion: netDebVer,
		JavaMajor:         javaMajor,
		Arch:              arch,
	}, nil
}

func extractFromDeb(debPath, outDir string) (NetworkInfo, string, error) {
	info, err := inspectDeb(debPath)
	if err != nil {
		return NetworkInfo{}, "", err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return NetworkInfo{}, "", err
	}
	outTarPath := filepath.Join(outDir, fmt.Sprintf("unifi-network-%s-from-uos-deb13.tar.gz", info.NetworkVersion))
	outFile, err := os.Create(outTarPath)
	if err != nil {
		return NetworkInfo{}, "", err
	}
	gw := gzip.NewWriter(outFile)
	tw := tar.NewWriter(gw)

	var foundData bool
	err = walkDebAr(debPath, func(name string, body io.Reader) error {
		if !strings.HasPrefix(name, "data.tar") {
			return nil
		}
		foundData = true
		tr, cleanup, err := openCompressedTar(name, body)
		if err != nil {
			return err
		}
		defer cleanup()
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			p := normTarPath(hdr.Name)
			if p != unifiPrefix && !strings.HasPrefix(p, unifiPrefix+"/") {
				continue
			}
			if skipPaths[p] {
				continue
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
				if _, err := io.Copy(tw, tr); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		tw.Close()
		gw.Close()
		outFile.Close()
		os.Remove(outTarPath)
		return NetworkInfo{}, "", err
	}
	if !foundData {
		tw.Close()
		gw.Close()
		outFile.Close()
		os.Remove(outTarPath)
		return NetworkInfo{}, "", errors.New("deb archive is missing data.tar.*")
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
	return info, outTarPath, nil
}
