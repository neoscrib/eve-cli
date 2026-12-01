package auth

import (
	"context"
	"errors"
	"golang.org/x/oauth2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeProvider struct {
	count    atomic.Int32
	fail     bool
	identity Identity
	now      time.Time
}

func (f *fakeProvider) Discover(context.Context) (Metadata, error) { return Metadata{}, nil }
func (f *fakeProvider) Refresh(_ context.Context, _ Metadata, _ string, old *oauth2.Token) (*oauth2.Token, Identity, error) {
	f.count.Add(1)
	if f.fail {
		return nil, Identity{}, ErrReauthorize
	}
	if old.RefreshToken != "old-refresh" {
		return nil, Identity{}, errors.New("rotation was not serialized")
	}
	id := f.identity
	id.Expires = f.now.Add(time.Hour)
	return &oauth2.Token{AccessToken: "new-access", RefreshToken: "rotated-refresh", Expiry: id.Expires, TokenType: "Bearer"}, id, nil
}
func manager(t *testing.T) (*Manager, *fakeProvider) {
	t.Helper()
	now := time.Now()
	f := &fakeProvider{identity: Identity{ID: "12345678", Name: "Alpha", Scopes: []string{"scope-a"}}, now: now}
	m, e := NewManager(filepath.Join(t.TempDir(), "eve"), "file", f)
	if e != nil {
		t.Fatal(e)
	}
	return m, f
}
func save(t *testing.T, m *Manager, id, name string, expiry time.Time) {
	t.Helper()
	e := m.SaveLogin(context.Background(), Identity{ID: id, Name: name, Scopes: []string{"scope-a"}, Expires: expiry}, "client", &oauth2.Token{AccessToken: "synthetic-access", RefreshToken: "old-refresh", TokenType: "Bearer", Expiry: expiry})
	if e != nil {
		t.Fatal(e)
	}
}
func TestProfilesIsolationAndSelection(t *testing.T) {
	m, _ := manager(t)
	ctx := context.Background()
	save(t, m, "12345678", "Alpha", time.Now().Add(time.Hour))
	save(t, m, "23456789", "Beta", time.Now().Add(time.Hour))
	p, e := m.List(ctx)
	if e != nil || p.Active != "12345678" || len(p.Characters) != 2 {
		t.Fatal(p, e)
	}
	if _, e = m.Use(ctx, "beta"); e != nil {
		t.Fatal(e)
	}
	selected, e := m.Selected(ctx, "")
	if e != nil || selected.ID != "23456789" {
		t.Fatal(selected, e)
	}
	if _, e = m.Selected(ctx, "does-not-exist"); e == nil {
		t.Fatal("silent selection fallback")
	}
	if e = m.Remove(ctx, "23456789", false); e != nil {
		t.Fatal(e)
	}
	p, _ = m.List(ctx)
	if p.Active != "" || len(p.Characters) != 1 {
		t.Fatal("silently selected another profile")
	}
	if _, e = m.Selected(ctx, ""); e == nil {
		t.Fatal("active selection should require explicit choice")
	}
	if _, e = m.Tokens.Get("12345678"); e != nil {
		t.Fatal("other token deleted")
	}
	b, e := os.ReadFile(filepath.Join(m.Directory, "profiles.json"))
	if e != nil || strings.Contains(string(b), "synthetic-access") || strings.Contains(string(b), "old-refresh") {
		t.Fatal("token leaked into metadata")
	}
}
func TestConcurrentRefreshRotation(t *testing.T) {
	m, f := manager(t)
	save(t, m, "12345678", "Alpha", time.Now().Add(-time.Hour))
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			_, token, e := m.Access(context.Background(), "", "client", false)
			if e != nil {
				t.Error(e)
				return
			}
			if token.RefreshToken != "rotated-refresh" {
				t.Error("rotation lost")
			}
		})
	}
	wg.Wait()
	if f.count.Load() != 1 {
		t.Fatal("refresh count", f.count.Load())
	}
	stored, e := m.Tokens.Get("12345678")
	if e != nil || stored.Token.RefreshToken != "rotated-refresh" {
		t.Fatal(e)
	}
}
func TestRevokedRefreshDoesNotLoop(t *testing.T) {
	m, f := manager(t)
	f.fail = true
	save(t, m, "12345678", "Alpha", time.Now().Add(-time.Hour))
	for range 2 {
		_, _, e := m.Access(context.Background(), "", "client", false)
		if !errors.Is(e, ErrReauthorize) {
			t.Fatal(e)
		}
	}
	if f.count.Load() != 1 {
		t.Fatal("revoked grant retried")
	}
	p, _ := m.List(context.Background())
	if !p.Characters[0].Reauthorize {
		t.Fatal("reauthorization not recorded")
	}
}
func TestRefreshIdentityCannotChange(t *testing.T) {
	m, f := manager(t)
	f.identity.ID = "23456789"
	save(t, m, "12345678", "Alpha", time.Now().Add(-time.Hour))
	if _, _, e := m.Access(context.Background(), "", "client", true); e == nil {
		t.Fatal("identity change accepted")
	}
}
func TestFileSafety(t *testing.T) {
	m, _ := manager(t)
	save(t, m, "12345678", "Alpha", time.Now().Add(time.Hour))
	path := filepath.Join(m.Directory, "credentials-12345678.json")
	info, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0600 {
			t.Fatal(info.Mode())
		}
		if e = os.Chmod(path, 0644); e != nil {
			t.Fatal(e)
		}
		if _, e = m.Tokens.Get("12345678"); e == nil {
			t.Fatal("insecure credentials read")
		}
		os.Chmod(path, 0600)
	}
	if _, e = m.Tokens.Get("../outside"); e == nil {
		t.Fatal("path traversal")
	}
	if runtime.GOOS != "windows" {
		os.Remove(path)
		target := filepath.Join(t.TempDir(), "target")
		os.WriteFile(target, []byte("untouched"), 0600)
		if e = os.Symlink(target, path); e != nil {
			t.Fatal(e)
		}
		if _, e = m.Tokens.Get("12345678"); e == nil {
			t.Fatal("symlink read")
		}
		if e = m.Tokens.Set("12345678", Credentials{}); e == nil {
			t.Fatal("symlink replaced")
		}
		b, _ := os.ReadFile(target)
		if string(b) != "untouched" {
			t.Fatal("symlink target modified")
		}
	}
}
func TestClientBindingAndScopes(t *testing.T) {
	m, f := manager(t)
	save(t, m, "12345678", "Alpha", time.Now().Add(time.Hour))
	if _, _, e := m.Access(context.Background(), "", "different-client", false); e == nil {
		t.Fatal("wrong client accepted")
	}
	if f.count.Load() != 0 {
		t.Fatal("unexpected refresh")
	}
	requirements := []map[string][]string{{"OAuth2": {"a", "b"}}, {"OAuth2": {"c"}}}
	if ScopesSatisfied(requirements, []string{"a"}) || !ScopesSatisfied(requirements, []string{"c"}) || !ScopesSatisfied(requirements, []string{"a", "b"}) {
		t.Fatal("scope alternatives incorrect")
	}
}

func TestRemoveAllAndRelogin(t *testing.T) {
	m, _ := manager(t)
	ctx := context.Background()
	save(t, m, "12345678", "Alpha", time.Now().Add(time.Hour))
	save(t, m, "23456789", "Beta", time.Now().Add(time.Hour))
	if e := m.Remove(ctx, "", true); e != nil {
		t.Fatal(e)
	}
	p, e := m.List(ctx)
	if e != nil || len(p.Characters) != 0 || p.Active != "" {
		t.Fatal(p, e)
	}
	for _, id := range []string{"12345678", "23456789"} {
		if _, e := m.Tokens.Get(id); e == nil {
			t.Fatal("removed token survived")
		}
	}
	save(t, m, "23456789", "Beta", time.Now().Add(time.Hour))
	p, _ = m.List(ctx)
	if p.Active != "23456789" {
		t.Fatal(p)
	}
}
func TestRevokedProfileCanReauthorize(t *testing.T) {
	m, f := manager(t)
	f.fail = true
	ctx := context.Background()
	save(t, m, "12345678", "Alpha", time.Now().Add(-time.Hour))
	m.Access(ctx, "", "client", false)
	save(t, m, "12345678", "Alpha", time.Now().Add(time.Hour))
	p, _, e := m.Access(ctx, "", "client", false)
	if e != nil || p.Reauthorize {
		t.Fatal(p, e)
	}
}
