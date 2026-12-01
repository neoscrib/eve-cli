package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseVersions(t *testing.T) {
	for _, version := range []string{"0.0.0", "0.1.0", "1.2.3-rc.1", "1.2.3-0", "1.2.3-alpha-beta.2+build.001", "1.2.3+sha-deadbeef"} {
		if !semver.MatchString(version) {
			t.Errorf("valid version rejected: %s", version)
		}
	}
	for _, version := range []string{"", "v0.1.0", "1.2", "01.2.3", "1.02.3", "1.2.03", "1.2.3-01", "1.2.3-rc.01", "1.2.3-", "1.2.3+", "1.2.3+build..1", "1.2.3/other", "1.2.3\n", "1.2.3 -X other", "$(command)"} {
		if semver.MatchString(version) {
			t.Errorf("invalid version accepted: %q", version)
		}
	}
}

func releaseFixture(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.Mkdir("docs", 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"README.md", "docs/reference.md", "docs/releasing.md", "docs/documentation.md", ".env", "credentials.json"} {
		if err := os.WriteFile(name, []byte("synthetic "+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func fakeBuild(_ context.Context, target target, version, output string) error {
	return os.WriteFile(output, []byte(target.OS+"/"+target.Arch+" "+version), 0755)
}

func TestPackagesContainOnlyBinaryAndPublicDocsWithChecksums(t *testing.T) {
	releaseFixture(t)
	version := "0.2.0-rc.1+build.001"
	if err := packageRelease(context.Background(), version, "dist", fakeBuild); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("dist")
	if err != nil || len(entries) != 7 {
		t.Fatal("expected six archives and one checksum manifest", entries, err)
	}
	manifest, err := os.ReadFile("dist/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(manifest)), "\n")
	if len(lines) != 6 {
		t.Fatal("missing checksums", string(manifest))
	}
	for _, line := range lines {
		hash, name, ok := strings.Cut(line, "  ")
		if !ok {
			t.Fatal(line)
		}
		data, err := os.ReadFile(filepath.Join("dist", name))
		if err != nil || hash != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatal("checksum mismatch", name, err)
		}
		members := map[string][]byte{}
		if strings.HasSuffix(name, ".zip") {
			reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range reader.File {
				entry, err := file.Open()
				if err != nil {
					t.Fatal(err)
				}
				members[file.Name], err = io.ReadAll(entry)
				entry.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
		} else {
			gz, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			reader := tar.NewReader(gz)
			for {
				header, err := reader.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if header.Name == "eve" && header.Mode != 0755 {
					t.Fatal("binary lost executable permissions", header.Mode)
				}
				members[header.Name], err = io.ReadAll(reader)
				if err != nil {
					t.Fatal(err)
				}
			}
			gz.Close()
		}
		binary := "eve"
		if strings.Contains(name, "_windows_") {
			binary = "eve.exe"
		}
		if len(members) != 5 || !strings.Contains(string(members[binary]), version) {
			t.Fatal("missing binary or unexpected files in archive", name, members)
		}
		for _, doc := range []string{"README.md", "docs/reference.md", "docs/releasing.md", "docs/documentation.md"} {
			if string(members[doc]) != "synthetic "+doc {
				t.Fatal("missing or changed document", name, doc)
			}
		}
		// Rebuilding the same fixture must preserve archive bytes and checksums.
		other := "repeat"
		if _, err := os.Stat(other); os.IsNotExist(err) {
			if err := packageRelease(context.Background(), version, other, fakeBuild); err != nil {
				t.Fatal(err)
			}
		}
		repeated, err := os.ReadFile(filepath.Join(other, name))
		if err != nil || !bytes.Equal(data, repeated) {
			t.Fatal("archive metadata is nondeterministic", name, err)
		}
	}
	for _, target := range []string{"linux_amd64.tar.gz", "linux_arm64.tar.gz", "darwin_amd64.tar.gz", "darwin_arm64.tar.gz", "windows_amd64.zip", "windows_arm64.zip"} {
		if !strings.Contains(string(manifest), "eve-cli_"+version+"_"+target) {
			t.Fatal("missing platform", target)
		}
	}
}

func TestPackagingFailuresPreserveExistingFilesAndRemovePartialOutput(t *testing.T) {
	releaseFixture(t)
	if err := os.Mkdir("existing", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("existing/keep", []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := packageRelease(context.Background(), "0.1.0", "existing", fakeBuild); err == nil {
		t.Fatal("existing output was overwritten")
	}
	if data, err := os.ReadFile("existing/keep"); err != nil || string(data) != "keep" {
		t.Fatal("existing files changed", err)
	}
	builds := 0
	failure := func(ctx context.Context, target target, version, output string) error {
		builds++
		if builds == 2 {
			return errors.New("synthetic build failure")
		}
		return fakeBuild(ctx, target, version, output)
	}
	if err := packageRelease(context.Background(), "0.1.0", "failed", failure); err == nil {
		t.Fatal("build failure ignored")
	}
	if _, err := os.Stat("failed"); !os.IsNotExist(err) {
		t.Fatal("partial output left behind", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := packageRelease(ctx, "0.1.0", "cancelled", fakeBuild); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored", err)
	}
	if _, err := os.Stat("cancelled"); !os.IsNotExist(err) {
		t.Fatal("cancelled output left behind", err)
	}
	if err := packageRelease(context.Background(), "v0.1.0", "invalid", fakeBuild); err == nil {
		t.Fatal("invalid version accepted")
	}
	if _, err := os.Stat("invalid"); !os.IsNotExist(err) {
		t.Fatal("invalid version created output", err)
	}
}
