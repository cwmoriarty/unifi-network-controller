package uos

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
)

func writeArEntry(buf *bytes.Buffer, name string, payload []byte) {
	hdr := fmt.Sprintf("%-16s%-12d%-6d%-6d%-8o%-10d`\n", name, 0, 0, 0, 0o100644, len(payload))
	buf.WriteString(hdr)
	buf.Write(payload)
	if len(payload)%2 == 1 {
		buf.WriteByte('\n')
	}
}

func buildSyntheticUOSDeb(t *testing.T, dest, ver string) string {
	t.Helper()
	var ctrlTar bytes.Buffer
	ctw := tar.NewWriter(&ctrlTar)
	controlText := fmt.Sprintf("Package: unifi\nVersion: %s\nArchitecture: all\nDepends: mongodb-server (>= 1:3.6.0), unifi-core (>= 6.0.91), temurin-25-jre (>= 25.0.5)\n", ver)
	_ = ctw.WriteHeader(&tar.Header{Name: "./control", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(controlText))})
	_, _ = ctw.Write([]byte(controlText))
	_ = ctw.Close()
	var ctrlGz bytes.Buffer
	gw := gzip.NewWriter(&ctrlGz)
	_, _ = gw.Write(ctrlTar.Bytes())
	_ = gw.Close()

	var dataTar bytes.Buffer
	dtw := tar.NewWriter(&dataTar)
	for _, s := range []tarSpec{
		{Name: "./usr/lib/unifi/lib/ace.jar", Data: []byte("PK\x05\x06ace-11")},
		{Name: "./usr/lib/unifi/webapps/ROOT/app.js", Data: []byte("ui-11")},
		{Name: "./usr/lib/unifi/data", Typeflag: tar.TypeSymlink, Linkname: "/var/lib/unifi"},
		{Name: "./etc/init.d/unifi", Data: []byte("#!/bin/sh\n")},
	} {
		tf := s.Typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{Name: s.Name, Typeflag: tf, Mode: 0o644, Size: int64(len(s.Data)), Linkname: s.Linkname}
		if tf != tar.TypeReg {
			hdr.Size = 0
		}
		_ = dtw.WriteHeader(hdr)
		if tf == tar.TypeReg {
			_, _ = dtw.Write(s.Data)
		}
	}
	_ = dtw.Close()

	var dataXz bytes.Buffer
	xw, err := xz.NewWriter(&dataXz)
	if err != nil {
		t.Fatalf("xz writer: %v", err)
	}
	_, _ = xw.Write(dataTar.Bytes())
	if err := xw.Close(); err != nil {
		t.Fatalf("xz close: %v", err)
	}

	var deb bytes.Buffer
	deb.WriteString("!<arch>\n")
	writeArEntry(&deb, "debian-binary", []byte("2.0\n"))
	writeArEntry(&deb, "control.tar.gz", ctrlGz.Bytes())
	writeArEntry(&deb, "data.tar.xz", dataXz.Bytes())
	if err := os.WriteFile(dest, deb.Bytes(), 0o644); err != nil {
		t.Fatalf("write deb: %v", err)
	}
	return dest
}

func TestParseUOSDebFeedAndExtract11xDeb(t *testing.T) {
	apiJSON := `{"_embedded":{"firmware":[
		{"version":"v10.6.109-36013-1","channel":"release","platform":"uos-deb11-amd64","_links":{"data":{"href":"https://fw-download.ubnt.com/data/unifi/77c3-uos-deb11-amd64-10.6.109.deb"}}},
		{"version":"v11.1.61-38169-1","channel":"release","platform":"uos-deb13-amd64","_links":{"data":{"href":"https://fw-download.ubnt.com/data/unifi/80d2-uos-deb13-amd64-11.1.61-38169-1.deb"}}},
		{"version":"v11.1.61-38169-1","channel":"release","platform":"uos-deb13-arm64","_links":{"data":{"href":"https://fw-download.ubnt.com/data/unifi/d53b-uos-deb13-arm64-11.1.61-38169-1.deb"}}}
	]}}`

	rels, err := ParseUnifiAppAPI(apiJSON)
	if err != nil {
		t.Fatalf("ParseUnifiAppAPI: %v", err)
	}
	if len(rels) == 0 || rels[0].Version != "11.1.61" || !strings.Contains(rels[0].URL, "uos-deb13") {
		t.Fatalf("expected 11.1.61 uos-deb13 first, got %+v", rels)
	}

	tmp := t.TempDir()
	debPath := buildSyntheticUOSDeb(t, filepath.Join(tmp, "80d2-uos-deb13-amd64-11.1.61-38169-1.deb"), "11.1.61-38169-1")

	info, err := InspectUOSNetwork(debPath, "")
	if err != nil {
		t.Fatalf("InspectUOSNetwork(.deb): %v", err)
	}
	if info.NetworkVersion != "11.1.61" || info.JavaMajor != 25 {
		t.Fatalf("unexpected deb info: %+v", info)
	}

	_, payload, err := ExtractNetworkPayload(debPath, filepath.Join(tmp, "out"), "")
	if err != nil {
		t.Fatalf("ExtractNetworkPayload(.deb): %v", err)
	}
	f, err := os.Open(payload)
	if err != nil {
		t.Fatalf("open payload: %v", err)
	}
	defer f.Close()
	gr, _ := gzip.NewReader(f)
	defer gr.Close()
	tr := tar.NewReader(gr)
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		seen[hdr.Name] = true
	}
	if !seen["usr/lib/unifi/lib/ace.jar"] || !seen["usr/lib/unifi/webapps/ROOT/app.js"] {
		t.Fatalf("missing extracted files: %v", seen)
	}
	if seen["usr/lib/unifi/data"] || seen["etc/init.d/unifi"] {
		t.Fatalf("unwanted files leaked: %v", seen)
	}
}
