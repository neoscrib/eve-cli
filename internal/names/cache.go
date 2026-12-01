package names

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Entries contain public names only. FetchedAt permits changing TTL policy for
// existing entries, and zero TTL means retain until explicit refresh.
type Entry struct {
	Key       Key       `json:"key"`
	Name      string    `json:"name,omitempty"`
	Category  string    `json:"category,omitempty"`
	FetchedAt time.Time `json:"fetched_at"`
	Missing   bool      `json:"missing,omitempty"`
}
type Cache struct{ Directory string }

func Directory() (string, error) {
	root, e := os.UserCacheDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(root, "eve", "names"), nil
}
func (c Cache) path(k Key) (string, error) {
	if c.Directory == "" {
		return "", errors.New("missing name cache directory")
	}
	if !Valid(k) {
		return "", errors.New("invalid name cache key")
	}
	return filepath.Join(c.Directory, k.Kind, k.ID+".json"), nil
}
func (c Cache) Get(k Key) (Entry, error) {
	p, e := c.path(k)
	if e != nil {
		return Entry{}, e
	}
	info, e := os.Lstat(p)
	if e != nil {
		return Entry{}, e
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return Entry{}, errors.New("invalid name cache entry")
	}
	f, e := os.Open(p)
	if e != nil {
		return Entry{}, e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(info, opened) {
		return Entry{}, errors.New("name cache entry changed while opening")
	}
	b, e := io.ReadAll(io.LimitReader(f, 64<<10+1))
	if len(b) > 64<<10 {
		return Entry{}, errors.New("name cache entry too large")
	}
	if e != nil {
		return Entry{}, e
	}
	var entry Entry
	if e = json.Unmarshal(b, &entry); e != nil || entry.Key != k || entry.FetchedAt.IsZero() || (!entry.Missing && (entry.Name == "" || !categoryMatches(k.Kind, entry.Category))) {
		return Entry{}, errors.New("invalid name cache entry")
	}
	return entry, nil
}
func (c Cache) Put(entry Entry) error {
	p, e := c.path(entry.Key)
	if e != nil {
		return e
	}
	if len(entry.Name) > 4096 {
		return errors.New("name exceeds cache limit")
	}
	if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	b, e := json.Marshal(entry)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(p), ".name-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return replaceCacheFile(f.Name(), p)
}
func (c Cache) Keys(limit int) ([]Key, error) {
	keys := []Key{}
	e := filepath.WalkDir(c.Directory, func(path string, d fs.DirEntry, walkErr error) error {
		if os.IsNotExist(walkErr) && path == c.Directory {
			return fs.SkipDir
		}
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks are not allowed in name cache")
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		rel, e := filepath.Rel(c.Directory, path)
		if e != nil {
			return e
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 2 {
			return nil
		}
		k := Key{Kind: parts[0], ID: strings.TrimSuffix(parts[1], ".json")}
		if Valid(k) {
			if len(keys) >= limit {
				return fmt.Errorf("name cache exceeds refresh limit %d; refresh a narrower table or clear the cache", limit)
			}
			keys = append(keys, k)
		}
		return nil
	})
	if errors.Is(e, fs.ErrNotExist) {
		return keys, nil
	}
	return keys, e
}
