package config

import (
	"encoding/json"
	"fmt"
	"github.com/neoscrib/eve-cli/internal/spec"
	"os"
	"path/filepath"
)

// DefaultClientID identifies the public eve-cli SSO application. It is not a secret.
const DefaultClientID = "815812dc2d734680816d5fc05ca2e088"

type Config struct {
	ResolveIDs         bool   `json:"resolve_ids"`
	NameCacheTTL       string `json:"name_cache_ttl"`
	StaticNameCacheTTL string `json:"static_name_cache_ttl"`
	CredentialStore    string `json:"credential_store"`
	ClientID           string `json:"client_id,omitempty"`
	RedirectURI        string `json:"redirect_uri,omitempty"`
	CompatibilityDate  string `json:"compatibility_date"`
	UserAgent          string `json:"user_agent"`
}

func Path() (string, error) {
	base, e := os.UserConfigDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(base, "eve", "config.json"), nil
}

// Defaults returns portable built-in settings without reading local files.
func Defaults() Config {
	return Config{ResolveIDs: true, NameCacheTTL: "24h", StaticNameCacheTTL: "0", CredentialStore: "keyring", ClientID: DefaultClientID, RedirectURI: "http://127.0.0.1:42832/callback", CompatibilityDate: spec.CompatibilityDate, UserAgent: "eve/0.1.0"}
}
func Load() (Config, error) {
	c := Defaults()
	path, e := Path()
	if e != nil {
		return c, e
	}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return c, nil
	}
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return c, fmt.Errorf("invalid config: %w", e)
	}
	if c.ClientID == "" {
		c.ClientID = DefaultClientID
	}
	return c, nil
}
func Save(c Config) error {
	path, e := Path()
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".config-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e != nil {
		f.Close()
		return e
	}
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
