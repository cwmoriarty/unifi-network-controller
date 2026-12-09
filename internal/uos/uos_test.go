package uos

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type tarSpec struct {
	Name     string
	Typeflag byte
	Data     []byte
	Linkname string
	Mode     int64
}

func makeLayerTarGz(t *testing.T, specs []tarSpec) ([]byte, string, string) {
	t.Helper()
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	for _, s := range specs {
		tf := s.Typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := s.Mode
		if mode == 0 {
			if tf == tar.TypeDir {
				mode = 0o755
			} else if tf == tar.TypeSymlink {
				mode = 0o777
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     s.Name,
			Typeflag: tf,
			Mode:     mode,
			Size:     int64(len(s.Data)),
			Linkname: s.Linkname,
		}
		if tf != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", s.Name, err)
		}
		if tf == tar.TypeReg && len(s.Data) > 0 {
			if _, err := tw.Write(s.Data); err != nil {
				t.Fatalf("write tar body %s: %v", s.Name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	diffSum := sha256.Sum256(raw.Bytes())
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(raw.Bytes()); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	gzSum := sha256.Sum256(gzBuf.Bytes())
	return gzBuf.Bytes(), hex.EncodeToString(gzSum[:]), hex.EncodeToString(diffSum[:])
}

func buildSyntheticUOSBinary(t *testing.T, dest string, netVer string) string {
	t.Helper()
	l0Gz, l0Sha, diff0 := makeLayerTarGz(t, []tarSpec{
		{Name: "usr", Typeflag: tar.TypeDir},
		{Name: "usr/lib", Typeflag: tar.TypeDir},
		{Name: "usr/lib/unifi", Typeflag: tar.TypeDir},
		{Name: "usr/lib/unifi/lib", Typeflag: tar.TypeDir},
		{Name: "usr/lib/unifi/lib/stale.jar", Data: []byte("old")},
		{Name: "usr/lib/unifi/legacy", Typeflag: tar.TypeDir},
		{Name: "usr/lib/unifi/legacy/removed.txt", Data: []byte("bye")},
	})
	l1Gz, l1Sha, diff1 := makeLayerTarGz(t, []tarSpec{
		{Name: "usr/lib/unifi/lib/.wh.stale.jar"},
		{Name: "usr/lib/unifi/legacy/.wh..wh..opq"},
		{Name: "usr/lib/unifi/legacy/kept.txt", Data: []byte("kept")},
		{Name: "usr/lib/unifi/lib/ace.jar", Data: []byte("PK\x05\x06fake-ace-jar")},
		{Name: "usr/lib/unifi/data", Typeflag: tar.TypeSymlink, Linkname: "/var/lib/unifi"},
		{Name: "usr/lib/unifi/logs", Typeflag: tar.TypeSymlink, Linkname: "/var/log/unifi"},
		{Name: "usr/share/unifi-core/app/server.js", Data: []byte("uos-core")},
		{Name: "usr/lib/postgresql/16/bin/postgres", Data: []byte("pg")},
	})

	cfgBytes, _ := json.Marshal(map[string]any{
		"architecture": "amd64",
		"os":           "linux",
		"rootfs": map[string]any{
			"type":     "layers",
			"diff_ids": []string{"sha256:" + diff0, "sha256:" + diff1},
		},
	})
	cfgSum := sha256.Sum256(cfgBytes)
	cfgSha := hex.EncodeToString(cfgSum[:])

	manifestBytes, _ := json.Marshal([]map[string]any{
		{
			"Config":   "blobs/sha256/" + cfgSha,
			"RepoTags": []string{"uosserver:deadbeef1234"},
			"Layers":   []string{"blobs/sha256/" + l0Sha, "blobs/sha256/" + l1Sha},
		},
	})

	// Intentionally write layer1 before layer0 in image.tar to catch manifest-order bugs.
	var imgBuf bytes.Buffer
	itw := tar.NewWriter(&imgBuf)
	for _, entry := range []struct {
		name string
		data []byte
	}{
		{"blobs/sha256/" + l1Sha, l1Gz},
		{"blobs/sha256/" + l0Sha, l0Gz},
		{"blobs/sha256/" + cfgSha, cfgBytes},
		{"manifest.json", manifestBytes},
	} {
		if err := itw.WriteHeader(&tar.Header{
			Name:     entry.name,
			Typeflag: tar.TypeReg,
			Mode:     0o644,
			Size:     int64(len(entry.data)),
		}); err != nil {
			t.Fatalf("write image.tar header: %v", err)
		}
		if _, err := itw.Write(entry.data); err != nil {
			t.Fatalf("write image.tar data: %v", err)
		}
	}
	if err := itw.Close(); err != nil {
		t.Fatalf("close image.tar: %v", err)
	}

	dpkgStatus := strings.Join([]string{
		"Package: temurin-25-jre",
		"Status: install ok installed",
		"Version: 25.0.5",
		"",
		"Package: unifi",
		"Status: install ok installed",
		"Version: " + netVer,
		"Depends: binutils, mongodb-server (>= 1:3.6.0), temurin-25-jre | openjdk-25-jre-headless",
		"",
	}, "\n")

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	for _, zf := range []struct {
		name string
		data []byte
	}{
		{"image.tar", imgBuf.Bytes()},
		{"trixie.dpkg.status", []byte(dpkgStatus)},
	} {
		w, err := zw.Create(zf.name)
		if err != nil {
			t.Fatalf("zip create %s: %v", zf.name, err)
		}
		if _, err := w.Write(zf.data); err != nil {
			t.Fatalf("zip write %s: %v", zf.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}

	// Prepend ELF header stub just like Ubiquiti's real self-extracting binary.
	elfStub := append([]byte{0x7f, 'E', 'L', 'F'}, bytes.Repeat([]byte{0}, 1020)...)
	if err := os.WriteFile(dest, append(elfStub, zipBuf.Bytes()...), 0o755); err != nil {
		t.Fatalf("write synthetic uos binary: %v", err)
	}
	return dest
}

func TestParseAndResolveUOSReleases(t *testing.T) {
	sample := `{"fileUrl":"https://fw-download.ubnt.com/data/unifi-os-server/5172-linux-x64-5.1.42-12e9e3cf-8f8b-4e54-928c-76b80a10c8a4.42-x64"}
	{"fileUrl":"https://fw-download.ubnt.com/data/unifi-os-server/e092-linux-x64-6.0.24-505c8a4f-4ea0-58f5-8d6b-51c934151388.24-x64"}
	{"fileUrl":"https://fw-download.ubnt.com/data/unifi-os-server/aaaa-linux-x64-6.0.9-11111111-2222-3333-4444-555555555555.9-x64"}
	{"fileUrl":"https://fw-download.ubnt.com/data/unifi-os-server/35c8-linux-arm64-6.0.24-9879694c-4a03-5aaf-97fd-5882a7b19704.24-arm64"}`

	rels := ParseUOSReleases(sample)
	var amd64Vers []string
	for _, r := range rels {
		if r.Arch == "amd64" {
			amd64Vers = append(amd64Vers, r.Version)
		}
	}
	// Numeric semver sort: 6.0.24 > 6.0.9 > 5.1.42
	want := []string{"6.0.24", "6.0.9", "5.1.42"}
	if strings.Join(amd64Vers, ",") != strings.Join(want, ",") {
		t.Fatalf("got amd64 versions %v, want %v", amd64Vers, want)
	}

	rel, err := ResolveUOSRelease("latest", "x86_64", func() (string, error) { return sample, nil })
	if err != nil {
		t.Fatalf("resolve latest: %v", err)
	}
	if rel.Version != "6.0.24" || rel.Arch != "amd64" {
		t.Fatalf("unexpected release: %+v", rel)
	}

	fb, err := ResolveUOSRelease("latest", "arm64", func() (string, error) { return "", errors.New("offline") })
	if err != nil {
		t.Fatalf("offline fallback: %v", err)
	}
	if fb.Version != "6.0.24" || fb.Arch != "arm64" {
		t.Fatalf("unexpected offline fallback: %+v", fb)
	}
}

func TestInspectExtractAndBuildFromELFZip(t *testing.T) {
	tmp := t.TempDir()
	uosBin := buildSyntheticUOSBinary(t, filepath.Join(tmp, "e092-linux-x64-6.1.0-abc.0-x64"), "11.0.12-40001-1")

	info, err := InspectUOSNetwork(uosBin, "")
	if err != nil {
		t.Fatalf("InspectUOSNetwork: %v", err)
	}
	if info.UOSVersion != "6.1.0" || info.NetworkVersion != "11.0.12" || info.JavaMajor != 25 || info.Arch != "amd64" {
		t.Fatalf("unexpected info: %+v", info)
	}

	outDir := filepath.Join(tmp, "out")
	res, err := BuildNetworkContainer(uosBin, outDir, BuildOptions{ImageRepo: "unifi-network"})
	if err != nil {
		t.Fatalf("BuildNetworkContainer: %v", err)
	}

	// Verify extracted .tar.gz contains ONLY usr/lib/unifi with whiteouts applied
	f, err := os.Open(res.PayloadTarGz)
	if err != nil {
		t.Fatalf("open payload: %v", err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	entries := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		entries[hdr.Name] = true
		if strings.Contains(hdr.Name, ".wh.") {
			t.Fatalf("whiteout leaked into output: %s", hdr.Name)
		}
		if strings.Contains(hdr.Name, "unifi-core") || strings.Contains(hdr.Name, "postgresql") {
			t.Fatalf("UniFi OS file leaked into output: %s", hdr.Name)
		}
	}
	if !entries["usr/lib/unifi/lib/ace.jar"] || !entries["usr/lib/unifi/legacy/kept.txt"] {
		t.Fatalf("expected unifi files missing: %v", entries)
	}
	if entries["usr/lib/unifi/lib/stale.jar"] || entries["usr/lib/unifi/legacy/removed.txt"] {
		t.Fatalf("whiteout targets still present: %v", entries)
	}
	if entries["usr/lib/unifi/data"] || entries["usr/lib/unifi/logs"] {
		t.Fatalf("data/logs symlinks should be stripped: %v", entries)
	}

	dfBytes, err := os.ReadFile(res.DockerfilePath)
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	if !strings.Contains(string(dfBytes), "eclipse-temurin:25-jre-noble") {
		t.Fatalf("Dockerfile missing Java 25 base image:\n%s", string(dfBytes))
	}

	if runtime.GOOS != "windows" {
		cmd := exec.Command("/bin/bash", "-n", res.EntrypointPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("entrypoint bash -n failed: %v\n%s", err, string(out))
		}
	}
}
