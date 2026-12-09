package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cwmoriarty/unifi-network-controller/internal/uos"
)

var version = "dev"

func usage() {
	fmt.Fprintf(os.Stderr, `unifi-network-controller (%s)
Extract the standalone UniFi Network Controller (/usr/lib/unifi) from Ubiquiti's
published UniFi OS Server binary on https://ui.com/download.

Usage:
  unifi-network-controller releases [--arch amd64|arm64] [--json]
  unifi-network-controller inspect  [--input FILE | --version latest] [--arch amd64|arm64] [--cache-dir ./cache] [--json]
  unifi-network-controller extract  [--input FILE | --version latest] [--arch amd64|arm64] [--output ./out]
  unifi-network-controller build    [--input FILE | --version latest] [--arch amd64|arm64] [--output ./out] [--image-repo unifi-network] [--docker-build docker|podman]
  unifi-network-controller version
`, version)
}

func resolveSource(source, input, ver, arch, cacheDir string, force bool) (string, string, error) {
	if input != "" {
		override := ver
		if override == "latest" {
			override = ""
		}
		return input, override, nil
	}
	var (
		rel uos.Release
		err error
	)
	switch source {
	case "uos-api", "":
		rel, err = uos.ResolveUnifiAppRelease(ver, arch, nil)
	case "uos-installer":
		rel, err = uos.ResolveUOSRelease(ver, arch, nil)
	default:
		return "", "", fmt.Errorf("unknown --source %q (expected uos-api or uos-installer)", source)
	}
	if err != nil {
		return "", "", err
	}
	dest := filepath.Join(cacheDir, rel.Filename)
	fmt.Fprintf(os.Stderr, "Resolving UniFi Network %s (%s) from %s\n", rel.Version, rel.Arch, rel.URL)
	lastPct := -10
	err = uos.DownloadFile(rel.URL, dest, rel.SHA256, force, func(done, total int64) {
		if total > 0 {
			pct := int(done * 100 / total)
			if pct >= lastPct+10 || pct == 100 {
				lastPct = pct
				fmt.Fprintf(os.Stderr, "Downloading %s: %d%% (%d MB / %d MB)\n", rel.Filename, pct, done/(1024*1024), total/(1024*1024))
			}
		}
	})
	if err != nil {
		return "", "", err
	}
	if rel.SHA256 != "" {
		fmt.Fprintf(os.Stderr, "Verified Ubiquiti SHA-256: %s\n", rel.SHA256)
	}
	return dest, rel.Version, nil
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	switch sub {
	case "version", "-v", "--version":
		fmt.Println(version)
	case "-h", "--help", "help":
		usage()
	case "releases":
		fs := flag.NewFlagSet("releases", flag.ExitOnError)
		source := fs.String("source", "uos-api", "Source feed: uos-api (11.x uos-deb13) or uos-installer (ui.com/download)")
		arch := fs.String("arch", "", "Filter by architecture (amd64 or arm64)")
		asJSON := fs.Bool("json", false, "Emit JSON output")
		_ = fs.Parse(args)
		var rels []uos.Release
		if *source == "uos-installer" {
			rels = uos.ListUOSReleases(nil)
		} else {
			rels = uos.ListUnifiAppReleases(nil)
		}
		if *arch != "" {
			norm, err := uos.NormalizeArch(*arch)
			dieIf(err)
			var filtered []uos.Release
			for _, r := range rels {
				if r.Arch == norm {
					filtered = append(filtered, r)
				}
			}
			rels = filtered
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			dieIf(enc.Encode(rels))
			return
		}
		for _, r := range rels {
			fmt.Printf("%-10s %-6s %s\n", r.Version, r.Arch, r.URL)
		}
	case "inspect":
		fs := flag.NewFlagSet("inspect", flag.ExitOnError)
		source := fs.String("source", "uos-api", "Source feed: uos-api (11.x uos-deb13) or uos-installer")
		input := fs.String("input", "", "Local UniFi OS Server binary or uos-deb13 .deb")
		ver := fs.String("version", "latest", "Version to fetch (default: latest)")
		arch := fs.String("arch", "", "Target architecture (amd64 or arm64)")
		cacheDir := fs.String("cache-dir", "./cache", "Download cache directory")
		force := fs.Bool("force-download", false, "Re-download even if cached")
		asJSON := fs.Bool("json", false, "Emit JSON output")
		_ = fs.Parse(args)

		binPath, override, err := resolveSource(*source, *input, *ver, *arch, *cacheDir, *force)
		dieIf(err)
		info, err := uos.InspectUOSNetwork(binPath, override)
		dieIf(err)
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			dieIf(enc.Encode(info))
			return
		}
		fmt.Printf("Source:          %s\n", info.SourcePath)
		fmt.Printf("UniFi OS Source: %s (%s)\n", info.UOSVersion, info.Arch)
		fmt.Printf("Bundled Network: %s (%s)\n", info.NetworkVersion, info.NetworkDebVersion)
		fmt.Printf("Required Java:   %d\n", info.JavaMajor)
	case "extract":
		fs := flag.NewFlagSet("extract", flag.ExitOnError)
		source := fs.String("source", "uos-api", "Source feed: uos-api (11.x uos-deb13) or uos-installer")
		input := fs.String("input", "", "Local UniFi OS Server binary or uos-deb13 .deb")
		ver := fs.String("version", "latest", "Version to fetch (default: latest)")
		arch := fs.String("arch", "", "Target architecture (amd64 or arm64)")
		cacheDir := fs.String("cache-dir", "./cache", "Download cache directory")
		force := fs.Bool("force-download", false, "Re-download even if cached")
		outDir := fs.String("output", "./out", "Output directory")
		_ = fs.Parse(args)

		binPath, override, err := resolveSource(*source, *input, *ver, *arch, *cacheDir, *force)
		dieIf(err)
		info, payload, err := uos.ExtractNetworkPayload(binPath, *outDir, override)
		dieIf(err)
		fmt.Printf("Extracted Network: %s (from %s)\n", info.NetworkVersion, info.UOSVersion)
		fmt.Printf("Required Java:     %d\n", info.JavaMajor)
		fmt.Printf("Payload archive:   %s\n", payload)
	case "build":
		fs := flag.NewFlagSet("build", flag.ExitOnError)
		source := fs.String("source", "uos-api", "Source feed: uos-api (11.x uos-deb13) or uos-installer")
		input := fs.String("input", "", "Local UniFi OS Server binary or uos-deb13 .deb")
		ver := fs.String("version", "latest", "Version to fetch (default: latest)")
		arch := fs.String("arch", "", "Target architecture (amd64 or arm64)")
		cacheDir := fs.String("cache-dir", "./cache", "Download cache directory")
		force := fs.Bool("force-download", false, "Re-download even if cached")
		outDir := fs.String("output", "./out", "Output directory")
		imageRepo := fs.String("image-repo", "unifi-network", "Docker image repository name")
		dockerBuild := fs.String("docker-build", "", "Optional runtime to build image: docker or podman")
		_ = fs.Parse(args)

		binPath, override, err := resolveSource(*source, *input, *ver, *arch, *cacheDir, *force)
		dieIf(err)
		res, err := uos.BuildNetworkContainer(binPath, *outDir, uos.BuildOptions{
			ImageRepo:          *imageRepo,
			UOSVersionOverride: override,
			DockerBuildRuntime: *dockerBuild,
		})
		dieIf(err)
		fmt.Printf("Extracted Network:     %s (from UniFi OS Server %s)\n", res.Info.NetworkVersion, res.Info.UOSVersion)
		fmt.Printf("Required Java:         %d\n", res.Info.JavaMajor)
		fmt.Printf("Extracted payload:     %s\n", res.PayloadTarGz)
		fmt.Printf("Dockerfile:            %s\n", res.DockerfilePath)
		fmt.Printf("Compose (embedded DB): %s\n", res.ComposePath)
		fmt.Printf("Compose (external DB): %s\n", res.ExternalMongoComposePath)
		fmt.Printf("Proxmox LXC helper:    %s\n", res.ProxmoxScriptPath)
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", sub)
		usage()
		os.Exit(2)
	}
}

func dieIf(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
