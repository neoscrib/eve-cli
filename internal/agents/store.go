package agents

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const ManifestURL = "https://developers.eveonline.com/static-data/tranquility/latest.jsonl"
const maxArchive = 256 << 20

func Directory() (string, error) {
	base, e := os.UserCacheDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(base, "eve", "agents"), nil
}

type Store struct{ Directory string }

func (s Store) Path() string { return filepath.Join(s.Directory, "index.json.gz") }
func (s Store) Load() (*Index, error) {
	f, e := os.Open(s.Path())
	if os.IsNotExist(e) {
		return nil, fmt.Errorf("agent directory not installed; run eve agents update (downloads the official SDE archive)")
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	z, e := gzip.NewReader(f)
	if e != nil {
		return nil, fmt.Errorf("invalid agent index; run eve agents update --force")
	}
	defer z.Close()
	b, e := io.ReadAll(io.LimitReader(z, 32<<20+1))
	if e != nil || len(b) > 32<<20 {
		return nil, fmt.Errorf("invalid or oversized agent index; run eve agents update --force")
	}
	var index Index
	if e = json.Unmarshal(b, &index); e != nil {
		return nil, fmt.Errorf("invalid agent index JSON; run eve agents update --force")
	}
	if e = index.Validate(); e != nil {
		return nil, e
	}
	return &index, nil
}
func (s Store) Install(ctx context.Context, index *Index) error {
	if e := index.Validate(); e != nil {
		return e
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := os.MkdirAll(s.Directory, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(s.Directory, ".index-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	z := gzip.NewWriter(f)
	if e = json.NewEncoder(&boundedIndexWriter{Writer: z, remaining: 32 << 20}).Encode(index); e != nil {
		z.Close()
		return e
	}
	if e = z.Close(); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	return os.Rename(f.Name(), s.Path())
}

type Updater struct {
	HTTP     *http.Client
	Store    Store
	Now      func() time.Time
	Progress func(string)
}

func officialSDE(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Host == "developers.eveonline.com" && u.User == nil && u.Fragment == "" && len(u.Path) > 13 && u.Path[:13] == "/static-data/"
}
func (u Updater) get(ctx context.Context, raw string) (*http.Response, error) {
	if !officialSDE(raw) {
		return nil, fmt.Errorf("untrusted SDE source")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "eve-cli/agents")
	resp, e := u.HTTP.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("SDE download failed; verify connectivity and --timeout")
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("SDE source returned HTTP %d", resp.StatusCode)
	}
	return resp, nil
}
func (u Updater) Update(ctx context.Context, force bool) (*Index, bool, error) {
	if e := os.MkdirAll(u.Store.Directory, 0700); e != nil {
		return nil, false, e
	}
	lock := filepath.Join(u.Store.Directory, ".update-lock")
	if e := os.Mkdir(lock, 0700); e != nil {
		return nil, false, fmt.Errorf("agent update lock unavailable; ensure no update is running before removing %s", lock)
	}
	defer os.Remove(lock)
	resp, e := u.get(ctx, ManifestURL)
	if e != nil {
		return nil, false, e
	}
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 64<<10))
	build := int64(0)
	for scanner.Scan() {
		var r struct {
			Key   string `json:"_key"`
			Build int64  `json:"buildNumber"`
		}
		if e = json.Unmarshal(scanner.Bytes(), &r); e != nil {
			resp.Body.Close()
			return nil, false, fmt.Errorf("invalid SDE manifest")
		}
		if r.Key == "sde" {
			build = r.Build
		}
	}
	resp.Body.Close()
	if scanner.Err() != nil || build <= 0 {
		return nil, false, fmt.Errorf("official SDE manifest is missing a valid build number")
	}
	if !force {
		if current, e := u.Store.Load(); e == nil && current.Provenance.Build == build && current.Provenance.Rules == RulesVersion {
			return current, false, nil
		}
	}
	source := "https://developers.eveonline.com/static-data/tranquility/eve-online-static-data-" + strconv.FormatInt(build, 10) + "-jsonl.zip"
	resp, e = u.get(ctx, source)
	if e != nil {
		return nil, false, e
	}
	defer resp.Body.Close()
	if resp.ContentLength > maxArchive {
		return nil, false, fmt.Errorf("official SDE archive exceeds 256 MiB safety limit")
	}
	if u.Progress != nil {
		size := "unknown size, limited to 256 MiB"
		if resp.ContentLength >= 0 {
			size = fmt.Sprintf("%.1f MiB", float64(resp.ContentLength)/(1<<20))
		}
		u.Progress(fmt.Sprintf("Downloading official SDE build %d (%s); keeping the existing index until validation succeeds.", build, size))
	}
	f, e := os.CreateTemp(u.Store.Directory, ".sde-*.zip")
	if e != nil {
		return nil, false, e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	hash := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, hash), io.LimitReader(resp.Body, maxArchive+1))
	if e != nil {
		return nil, false, fmt.Errorf("SDE download interrupted: %w", e)
	}
	if n > maxArchive {
		return nil, false, fmt.Errorf("SDE archive exceeds safety limit")
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return nil, false, fmt.Errorf("incomplete SDE archive download")
	}
	if e = f.Close(); e != nil {
		return nil, false, e
	}
	z, e := zip.OpenReader(f.Name())
	if e != nil {
		return nil, false, fmt.Errorf("SDE archive is not a valid ZIP")
	}
	defer z.Close()
	if u.Progress != nil {
		u.Progress("Building compact agent index from official JSONL datasets...")
	}
	index, e := ParseSDE(ctx, &z.Reader, build)
	if e != nil {
		return nil, false, e
	}
	now := time.Now()
	if u.Now != nil {
		now = u.Now()
	}
	index.Provenance.UpdatedAt = now.UTC()
	index.Provenance.Source = source
	index.Provenance.SHA256 = hex.EncodeToString(hash.Sum(nil))
	if e = u.Store.Install(ctx, index); e != nil {
		return nil, false, e
	}
	return index, true, nil
}

// Bound the uncompressed index to the same size accepted by Load so an oversized
// rebuild cannot replace a readable last-known-good index.
type boundedIndexWriter struct {
	io.Writer
	remaining int
}

func (w *boundedIndexWriter) Write(b []byte) (int, error) {
	if len(b) > w.remaining {
		return 0, fmt.Errorf("agent index exceeds 32 MiB safety limit")
	}
	n, e := w.Writer.Write(b)
	w.remaining -= n
	return n, e
}
