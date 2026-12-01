package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
)

// Credentials are deliberately separate from the printable profile metadata.
type Credentials struct {
	Token    *oauth2.Token `json:"token"`
	ClientID string        `json:"client_id"`
	Owner    string        `json:"owner,omitempty"`
}
type TokenStore interface {
	Get(string) (Credentials, error)
	Set(string, Credentials) error
	Delete(string) error
}
type KeyringStore struct{ Service string }

func NewKeyringStore(directory string) *KeyringStore {
	sum := sha256.Sum256([]byte(directory))
	return &KeyringStore{Service: "eve-cli-" + hex.EncodeToString(sum[:8])}
}
func (k *KeyringStore) Get(id string) (Credentials, error) {
	s, e := keyring.Get(k.Service, id)
	if e != nil {
		return Credentials{}, errors.New("OS credential store unavailable or token missing; unlock the store or run eve auth login")
	}
	var c Credentials
	if json.Unmarshal([]byte(s), &c) != nil || c.Token == nil {
		return c, errors.New("invalid stored credentials; run eve auth login")
	}
	return c, nil
}
func (k *KeyringStore) Set(id string, c Credentials) error {
	b, e := json.Marshal(c)
	if e != nil {
		return errors.New("encoding credentials failed")
	}
	if e = keyring.Set(k.Service, id, string(b)); e != nil {
		return errors.New("cannot save to OS credential store; unlock it or explicitly configure credential_store=file")
	}
	return nil
}
func (k *KeyringStore) Delete(id string) error {
	e := keyring.Delete(k.Service, id)
	if errors.Is(e, keyring.ErrNotFound) {
		return nil
	}
	if e != nil {
		return errors.New("cannot remove OS credential; unlock the credential store and retry")
	}
	return nil
}

type FileStore struct{ Directory string }

func (f *FileStore) path(id string) (string, error) {
	n, e := strconv.ParseInt(id, 10, 64)
	if e != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
		return "", errors.New("invalid character ID")
	}
	return filepath.Join(f.Directory, "credentials-"+id+".json"), nil
}
func (f *FileStore) Get(id string) (Credentials, error) {
	p, e := f.path(id)
	if e != nil {
		return Credentials{}, e
	}
	b, e := readPrivate(p)
	if e != nil {
		return Credentials{}, errors.New("credential file unavailable or insecure; run eve auth login or correct its permissions")
	}
	var c Credentials
	if json.Unmarshal(b, &c) != nil || c.Token == nil {
		return c, errors.New("invalid credential file; run eve auth login")
	}
	return c, nil
}
func (f *FileStore) Set(id string, c Credentials) error {
	p, e := f.path(id)
	if e != nil {
		return e
	}
	b, e := json.Marshal(c)
	if e != nil {
		return errors.New("encoding credentials failed")
	}
	return atomicPrivate(p, b)
}
func (f *FileStore) Delete(id string) error {
	p, e := f.path(id)
	if e != nil {
		return e
	}
	e = os.Remove(p)
	if os.IsNotExist(e) {
		return nil
	}
	return e
}
func ensureDirectory(dir string) error {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	info, e := os.Lstat(dir)
	if e != nil {
		return e
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("profile directory must be a real directory")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return errors.New("profile directory permissions must be 0700")
	}
	return nil
}
func readPrivate(path string) ([]byte, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, errors.New("profile file must be regular with mode 0600")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(info, opened) {
		return nil, errors.New("profile file changed while opening")
	}
	b, e := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if len(b) > 1<<20 {
		return nil, errors.New("profile file too large")
	}
	return b, e
}
func atomicPrivate(path string, b []byte) error {
	if e := ensureDirectory(filepath.Dir(path)); e != nil {
		return e
	}
	if info, e := os.Lstat(path); e == nil && !info.Mode().IsRegular() {
		return errors.New("refusing to replace nonregular profile file")
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".auth-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// Directory locking serializes CLI processes as well as goroutines, including
// refresh-token rotation. A crashed process leaves a lock requiring manual removal.
func lock(ctx context.Context, dir string) (func(), error) {
	return lockWithMkdir(ctx, dir, os.Mkdir)
}

func lockWithMkdir(ctx context.Context, dir string, mkdir func(string, os.FileMode) error) (func(), error) {
	if e := ensureDirectory(dir); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p := filepath.Join(dir, ".auth-lock")
	for {
		e := mkdir(p, 0700)
		if e == nil {
			return func() { _ = os.Remove(p) }, nil
		}
		if !lockBusy(e) {
			return nil, e
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("profile store is locked; if no eve process is running, remove %s: %w", p, ctx.Err())
		case <-timer.C:
		}
	}
}
