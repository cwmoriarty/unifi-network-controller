package uos

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	UIDownloadURL    = "https://ui.com/download"
	BrowserUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var linuxURLRe = regexp.MustCompile(
	`https://fw-download\.ubnt\.com/data/unifi-os-server/[0-9a-f]+-linux-(x64|arm64)-(\d+\.\d+\.\d+)-[0-9a-f-]+\.\d+-(?:x64|arm64)`,
)

type Release struct {
	Version  string `json:"version"`
	Arch     string `json:"arch"`
	URL      string `json:"url"`
	Filename string `json:"filename"`
	SHA256   string `json:"sha256,omitempty"`
}

var PinnedReleases = []Release{
	{
		Version:  "6.0.24",
		Arch:     "amd64",
		URL:      "https://fw-download.ubnt.com/data/unifi-os-server/e092-linux-x64-6.0.24-505c8a4f-4ea0-58f5-8d6b-51c934151388.24-x64",
		Filename: "e092-linux-x64-6.0.24-505c8a4f-4ea0-58f5-8d6b-51c934151388.24-x64",
	},
	{
		Version:  "6.0.24",
		Arch:     "arm64",
		URL:      "https://fw-download.ubnt.com/data/unifi-os-server/35c8-linux-arm64-6.0.24-9879694c-4a03-5aaf-97fd-5882a7b19704.24-arm64",
		Filename: "35c8-linux-arm64-6.0.24-9879694c-4a03-5aaf-97fd-5882a7b19704.24-arm64",
	},
}

func NormalizeArch(arch string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(arch))
	if raw == "" {
		raw = runtime.GOARCH
	}
	switch raw {
	case "amd64", "x86_64", "x64":
		return "amd64", nil
	case "arm64", "aarch64":
		return "arm64", nil
	default:
		return "", fmt.Errorf("unsupported architecture %q (expected amd64 or arm64)", arch)
	}
}

func compareSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va != vb {
			if va < vb {
				return -1
			}
			return 1
		}
	}
	return 0
}

func ParseUOSReleases(html string) []Release {
	seen := map[string]Release{}
	matches := linuxURLRe.FindAllStringSubmatch(html, -1)
	for _, m := range matches {
		url := m[0]
		arch := "amd64"
		if m[1] == "arm64" {
			arch = "arm64"
		}
		ver := m[2]
		key := ver + "|" + arch
		if _, ok := seen[key]; !ok {
			parts := strings.Split(url, "/")
			seen[key] = Release{
				Version:  ver,
				Arch:     arch,
				URL:      url,
				Filename: parts[len(parts)-1],
			}
		}
	}
	out := make([]Release, 0, len(seen))
	for _, r := range seen {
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

func FetchUIDownloadHTML() (string, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(http.MethodGet, UIDownloadURL, nil)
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
		return "", fmt.Errorf("GET %s returned HTTP %d", UIDownloadURL, resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func ListUOSReleases(fetcher func() (string, error)) []Release {
	if fetcher == nil {
		fetcher = FetchUIDownloadHTML
	}
	merged := map[string]Release{}
	for _, r := range PinnedReleases {
		merged[r.Version+"|"+r.Arch] = r
	}
	if html, err := fetcher(); err == nil {
		for _, r := range ParseUOSReleases(html) {
			merged[r.Version+"|"+r.Arch] = r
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

func ResolveUOSRelease(version, arch string, fetcher func() (string, error)) (Release, error) {
	normArch, err := NormalizeArch(arch)
	if err != nil {
		return Release{}, err
	}
	if fetcher == nil {
		fetcher = FetchUIDownloadHTML
	}
	target := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if target == "" {
		target = "latest"
	}

	var candidates []Release
	if html, err := fetcher(); err == nil {
		for _, r := range ParseUOSReleases(html) {
			if r.Arch == normArch {
				candidates = append(candidates, r)
			}
		}
	}
	if len(candidates) == 0 {
		for _, r := range PinnedReleases {
			if r.Arch == normArch {
				candidates = append(candidates, r)
			}
		}
	}
	if len(candidates) == 0 {
		return Release{}, fmt.Errorf("no UniFi OS Server releases found for %s", normArch)
	}
	if target == "latest" {
		return candidates[0], nil
	}
	for _, r := range candidates {
		if r.Version == target {
			return r, nil
		}
	}
	for _, r := range PinnedReleases {
		if r.Arch == normArch && r.Version == target {
			return r, nil
		}
	}
	return Release{}, fmt.Errorf("UniFi OS Server %q for %s not found on %s", version, normArch, UIDownloadURL)
}

func VerifyFileSHA256(filePath, expectedHex string) error {
	expected := strings.ToLower(strings.TrimSpace(expectedHex))
	if expected == "" {
		return nil
	}
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected {
		return fmt.Errorf("SHA-256 mismatch for %s: got %s, expected %s", filePath, actual, expected)
	}
	return nil
}

func DownloadFile(url, dest, expectedSHA256 string, force bool, progress func(done, total int64)) error {
	if !force {
		if st, err := os.Stat(dest); err == nil && st.Size() > 0 {
			if expectedSHA256 == "" || VerifyFileSHA256(dest, expectedSHA256) == nil {
				return nil
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := fmt.Sprintf("%s.part.%d", dest, os.Getpid())
	defer os.Remove(part)

	client := &http.Client{Timeout: 0}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", BrowserUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s failed with HTTP %d", url, resp.StatusCode)
	}

	out, err := os.Create(part)
	if err != nil {
		return err
	}
	buf := make([]byte, 1024*1024)
	var done int64
	total := resp.ContentLength
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return werr
			}
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			return rerr
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if total > 0 && done != total {
		return fmt.Errorf("incomplete download: got %d bytes, expected %d", done, total)
	}
	if err := VerifyFileSHA256(part, expectedSHA256); err != nil {
		return err
	}
	return os.Rename(part, dest)
}
