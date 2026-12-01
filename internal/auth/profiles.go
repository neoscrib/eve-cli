package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

type Profile struct {
	Identity
	ClientID    string `json:"client_id"`
	Reauthorize bool   `json:"reauthorization_required,omitempty"`
}
type Profiles struct {
	Active     string    `json:"active_character_id,omitempty"`
	Characters []Profile `json:"characters"`
}
type Provider interface {
	Discover(context.Context) (Metadata, error)
	Refresh(context.Context, Metadata, string, *oauth2.Token) (*oauth2.Token, Identity, error)
}
type Manager struct {
	Directory string
	Tokens    TokenStore
	Provider  Provider
	Now       func() time.Time
}

func NewManager(directory, backend string, provider Provider) (*Manager, error) {
	var tokens TokenStore
	switch backend {
	case "keyring", "":
		tokens = NewKeyringStore(directory)
	case "file":
		tokens = &FileStore{Directory: directory}
	default:
		return nil, errors.New("credential_store must be keyring or file")
	}
	return &Manager{Directory: directory, Tokens: tokens, Provider: provider, Now: time.Now}, nil
}
func (m *Manager) load() (Profiles, error) {
	p := Profiles{Characters: []Profile{}}
	b, e := readPrivate(filepath.Join(m.Directory, "profiles.json"))
	if os.IsNotExist(e) {
		return p, nil
	}
	if e != nil {
		return p, e
	}
	if e = json.Unmarshal(b, &p); e != nil {
		return p, errors.New("invalid profile metadata")
	}
	if p.Characters == nil {
		p.Characters = []Profile{}
	}
	return p, nil
}
func (m *Manager) save(p Profiles) error {
	sort.Slice(p.Characters, func(i, j int) bool { return p.Characters[i].ID < p.Characters[j].ID })
	b, e := json.MarshalIndent(p, "", "  ")
	if e != nil {
		return e
	}
	return atomicPrivate(filepath.Join(m.Directory, "profiles.json"), b)
}
func (m *Manager) List(ctx context.Context) (Profiles, error) {
	unlock, e := lock(ctx, m.Directory)
	if e != nil {
		return Profiles{}, e
	}
	defer unlock()
	return m.load()
}
func selectIndex(p Profiles, selector string) (int, error) {
	if selector == "" {
		selector = p.Active
	}
	if selector == "" {
		return -1, errors.New("no active EVE SSO character; run eve auth login or eve characters use <name-or-id>")
	}
	found := -1
	for i, c := range p.Characters {
		if c.ID == selector || strings.EqualFold(c.Name, selector) {
			if found != -1 {
				return -1, errors.New("character name is ambiguous; select by ID")
			}
			found = i
		}
	}
	if found < 0 {
		return -1, fmt.Errorf("selected character has no EVE SSO profile; run eve auth login")
	}
	return found, nil
}
func (m *Manager) Selected(ctx context.Context, selector string) (Profile, error) {
	p, e := m.List(ctx)
	if e != nil {
		return Profile{}, e
	}
	i, e := selectIndex(p, selector)
	if e != nil {
		return Profile{}, e
	}
	return p.Characters[i], nil
}
func (m *Manager) SaveLogin(ctx context.Context, id Identity, clientID string, t *oauth2.Token) error {
	unlock, e := lock(ctx, m.Directory)
	if e != nil {
		return e
	}
	defer unlock()
	p, e := m.load()
	if e != nil {
		return e
	}
	if t == nil || t.AccessToken == "" {
		return errors.New("missing login token")
	}
	if e = m.Tokens.Set(id.ID, Credentials{Token: t, ClientID: clientID, Owner: id.Owner}); e != nil {
		return e
	}
	profile := Profile{Identity: id, ClientID: clientID}
	profile.Owner = ""
	found := false
	for i, c := range p.Characters {
		if c.ID == id.ID {
			p.Characters[i] = profile
			found = true
		}
	}
	if !found {
		p.Characters = append(p.Characters, profile)
	}
	if p.Active == "" && len(p.Characters) == 1 {
		p.Active = id.ID
	}
	return m.save(p)
}
func (m *Manager) Use(ctx context.Context, selector string) (Profile, error) {
	unlock, e := lock(ctx, m.Directory)
	if e != nil {
		return Profile{}, e
	}
	defer unlock()
	p, e := m.load()
	if e != nil {
		return Profile{}, e
	}
	i, e := selectIndex(p, selector)
	if e != nil {
		return Profile{}, e
	}
	p.Active = p.Characters[i].ID
	return p.Characters[i], m.save(p)
}
func (m *Manager) Remove(ctx context.Context, selector string, all bool) error {
	unlock, e := lock(ctx, m.Directory)
	if e != nil {
		return e
	}
	defer unlock()
	p, e := m.load()
	if e != nil {
		return e
	}
	if all {
		for len(p.Characters) > 0 {
			c := p.Characters[0]
			if e = m.Tokens.Delete(c.ID); e != nil {
				return e
			}
			p.Characters = p.Characters[1:]
			if p.Active == c.ID {
				p.Active = ""
			}
			if e = m.save(p); e != nil {
				return e
			}
		}
		return nil
	}
	i, e := selectIndex(p, selector)
	if e != nil {
		return e
	}
	id := p.Characters[i].ID
	if e = m.Tokens.Delete(id); e != nil {
		return e
	}
	p.Characters = append(p.Characters[:i], p.Characters[i+1:]...)
	if p.Active == id {
		p.Active = ""
	}
	return m.save(p)
}
func (m *Manager) Access(ctx context.Context, selector, clientID string, force bool) (Profile, *oauth2.Token, error) {
	unlock, e := lock(ctx, m.Directory)
	if e != nil {
		return Profile{}, nil, e
	}
	defer unlock()
	p, e := m.load()
	if e != nil {
		return Profile{}, nil, e
	}
	i, e := selectIndex(p, selector)
	if e != nil {
		return Profile{}, nil, e
	}
	profile := p.Characters[i]
	if profile.Reauthorize {
		return profile, nil, ErrReauthorize
	}
	stored, e := m.Tokens.Get(profile.ID)
	if e != nil {
		return profile, nil, e
	}
	if stored.ClientID != clientID || clientID == "" {
		return profile, nil, errors.New("profile belongs to a different client_id; restore its client ID or run eve auth login")
	}
	t := stored.Token
	if t == nil {
		return profile, nil, ErrReauthorize
	}
	if !force && !t.Expiry.IsZero() && m.Now().Add(time.Minute).Before(t.Expiry) {
		return profile, t, nil
	}
	metadata, e := m.Provider.Discover(ctx)
	if e != nil {
		return profile, nil, e
	}
	newToken, id, e := m.Provider.Refresh(ctx, metadata, clientID, t)
	if e != nil {
		if errors.Is(e, ErrReauthorize) {
			p.Characters[i].Reauthorize = true
			if saveErr := m.save(p); saveErr != nil {
				return profile, nil, saveErr
			}
		}
		return profile, nil, e
	}
	if id.ID != profile.ID || (stored.Owner != "" && id.Owner != stored.Owner) {
		return profile, nil, errors.New("refreshed identity changed; run eve auth login")
	}
	if e = m.Tokens.Set(profile.ID, Credentials{Token: newToken, ClientID: clientID, Owner: id.Owner}); e != nil {
		return profile, nil, e
	}
	profile.Identity = id
	profile.Owner = ""
	p.Characters[i] = profile
	if e = m.save(p); e != nil {
		return profile, nil, e
	}
	return profile, newToken, nil
}

// ScopesSatisfied implements OR across OpenAPI alternatives and AND within one requirement.
func ScopesSatisfied(security []map[string][]string, granted []string) bool {
	if len(security) == 0 {
		return true
	}
	have := map[string]bool{}
	for _, s := range granted {
		have[s] = true
	}
	for _, alternative := range security {
		ok := true
		for scheme, scopes := range alternative {
			if scheme != "OAuth2" {
				ok = false
			}
			for _, s := range scopes {
				if !have[s] {
					ok = false
				}
			}
		}
		if ok {
			return true
		}
	}
	return false
}
