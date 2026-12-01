// package-release builds native release archives without contacting GitHub.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"time"
)

// The SemVer 2.0 expression published at https://semver.org/#is-there-a-suggested-regular-expression-regex-to-check-a-semver-string.
var semver = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

type target struct{ OS, Arch string }

var targets = []target{
	{"linux", "amd64"}, {"linux", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

type archiveFile struct {
	Name string
	Mode fs.FileMode
	Data []byte
}

func main() {
	version := flag.String("version", "", "SemVer without the v prefix (required)")
	out := flag.String("output", "dist", "New output directory (must not already exist)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(1)
	}
	if err := packageRelease(ctx, *version, *out, buildBinary); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Release archives and SHA256SUMS written to", *out)
}

func buildBinary(ctx context.Context, t target, version, output string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w -X github.com/neoscrib/eve-cli/internal/cli.Version="+version, "-o", output, "./cmd/eve")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t.OS, "GOARCH="+t.Arch)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func packageRelease(ctx context.Context, version, out string, build func(context.Context, target, string, string) error) error {
	if !semver.MatchString(version) {
		return fmt.Errorf("version must be SemVer without v, for example 0.1.0 or 0.2.0-rc.1")
	}
	// Include only these public documents, never workspace files or credentials.
	docs := []archiveFile{}
	for _, name := range []string{"README.md", "docs/reference.md", "docs/releasing.md", "docs/documentation.md"} {
		data, err := os.ReadFile(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		docs = append(docs, archiveFile{name, 0644, data})
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return fmt.Errorf("create release directory (use a new output path): %w", err)
	}
	complete := false
	defer func() {
		if !complete {
			os.RemoveAll(out) // Only the directory created by this invocation.
		}
	}()
	work, err := os.MkdirTemp(out, ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	var checksums bytes.Buffer
	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		binary, extension := "eve", ".tar.gz"
		if t.OS == "windows" {
			binary, extension = "eve.exe", ".zip"
		}
		path := filepath.Join(work, binary)
		if err := build(ctx, t, version, path); err != nil {
			return fmt.Errorf("build %s/%s: %w", t.OS, t.Arch, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files := append([]archiveFile{{binary, 0755, data}}, docs...)
		archive, err := encodeArchive(t.OS == "windows", files)
		if err != nil {
			return err
		}
		name := fmt.Sprintf("eve-cli_%s_%s_%s%s", version, t.OS, t.Arch, extension)
		if err := os.WriteFile(filepath.Join(out, name), archive, 0644); err != nil {
			return err
		}
		fmt.Fprintf(&checksums, "%x  %s\n", sha256.Sum256(archive), name)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "SHA256SUMS"), checksums.Bytes(), 0644); err != nil {
		return err
	}
	complete = true
	return nil
}

// Fixed timestamps, modes, and member order keep archive metadata deterministic.
func encodeArchive(windows bool, files []archiveFile) ([]byte, error) {
	var buffer bytes.Buffer
	if windows {
		writer := zip.NewWriter(&buffer)
		for _, file := range files {
			header := &zip.FileHeader{Name: file.Name, Method: zip.Deflate, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)}
			header.SetMode(file.Mode)
			entry, err := writer.CreateHeader(header)
			if err != nil {
				return nil, err
			}
			if _, err := entry.Write(file.Data); err != nil {
				return nil, err
			}
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
	} else {
		gz := gzip.NewWriter(&buffer)
		writer := tar.NewWriter(gz)
		for _, file := range files {
			header := &tar.Header{Name: file.Name, Mode: int64(file.Mode), Size: int64(len(file.Data)), ModTime: time.Unix(0, 0).UTC(), Typeflag: tar.TypeReg}
			if err := writer.WriteHeader(header); err != nil {
				return nil, err
			}
			if _, err := writer.Write(file.Data); err != nil {
				return nil, err
			}
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		if err := gz.Close(); err != nil {
			return nil, err
		}
	}
	return buffer.Bytes(), nil
}
