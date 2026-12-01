// Package auth implements native EVE SSO with PKCE and verified identities.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const MetadataURL = "https://login.eveonline.com/.well-known/oauth-authorization-server"

type Metadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}
type Service struct {
	HTTP *http.Client
	Now  func() time.Time
}

func NewService(timeout time.Duration) *Service {
	return &Service{HTTP: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("SSO redirects are not allowed") }}, Now: time.Now}
}
func trusted(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Host == "login.eveonline.com" && u.User == nil && u.Fragment == ""
}
func (s *Service) getJSON(ctx context.Context, raw string, v any) error {
	if !trusted(raw) {
		return errors.New("untrusted SSO endpoint")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return errors.New("invalid SSO request")
	}
	req.Header.Set("User-Agent", "eve-cli/0.1.0")
	resp, e := s.HTTP.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("SSO connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("SSO metadata returned HTTP %d", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if e != nil || len(b) > 1<<20 {
		return errors.New("invalid SSO metadata response")
	}
	if e = json.Unmarshal(b, v); e != nil {
		return errors.New("invalid SSO metadata JSON")
	}
	return nil
}
func (s *Service) Discover(ctx context.Context) (Metadata, error) {
	var m Metadata
	if e := s.getJSON(ctx, MetadataURL, &m); e != nil {
		return m, e
	}
	if m.Issuer != "https://login.eveonline.com" && m.Issuer != "https://login.eveonline.com/" {
		return m, errors.New("unexpected SSO issuer")
	}
	for _, raw := range []string{m.AuthorizationEndpoint, m.TokenEndpoint, m.JWKSURI} {
		if !trusted(raw) {
			return m, errors.New("untrusted SSO endpoint in metadata")
		}
	}
	return m, nil
}
func oauthConfig(m Metadata, clientID, redirect string, scopes []string) *oauth2.Config {
	return &oauth2.Config{ClientID: clientID, RedirectURL: redirect, Scopes: scopes, Endpoint: oauth2.Endpoint{AuthURL: m.AuthorizationEndpoint, TokenURL: m.TokenEndpoint, AuthStyle: oauth2.AuthStyleInParams}}
}

type Attempt struct{ URL, State, Verifier string }

func Begin(m Metadata, clientID, redirect string, scopes []string) (Attempt, error) {
	if clientID == "" {
		return Attempt{}, errors.New("configure client_id or EVE_CLIENT_ID before SSO login")
	}
	if _, e := CallbackURI(redirect); e != nil {
		return Attempt{}, e
	}
	stateBytes := make([]byte, 32)
	if _, e := rand.Read(stateBytes); e != nil {
		return Attempt{}, errors.New("generating OAuth state failed")
	}
	a := Attempt{State: base64.RawURLEncoding.EncodeToString(stateBytes), Verifier: oauth2.GenerateVerifier()}
	a.URL = oauthConfig(m, clientID, redirect, scopes).AuthCodeURL(a.State, oauth2.S256ChallengeOption(a.Verifier))
	return a, nil
}

var ErrReauthorize = errors.New("SSO authorization was revoked or expired; run eve auth login again")

func tokenError(e error) error {
	var re *oauth2.RetrieveError
	if errors.As(e, &re) {
		if re.ErrorCode == "invalid_grant" {
			return ErrReauthorize
		}
		return fmt.Errorf("SSO token request rejected (HTTP %d); verify client configuration and authorization", re.Response.StatusCode)
	}
	return errors.New("SSO token exchange failed")
}
func (s *Service) Exchange(ctx context.Context, m Metadata, clientID, redirect, code, verifier string) (*oauth2.Token, Identity, error) {
	if !trusted(m.TokenEndpoint) {
		return nil, Identity{}, errors.New("untrusted token endpoint")
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, s.HTTP)
	t, e := oauthConfig(m, clientID, redirect, nil).Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if e != nil {
		if ctx.Err() != nil {
			return nil, Identity{}, ctx.Err()
		}
		return nil, Identity{}, tokenError(e)
	}
	return s.validateToken(ctx, m, clientID, t)
}
func (s *Service) Refresh(ctx context.Context, m Metadata, clientID string, old *oauth2.Token) (*oauth2.Token, Identity, error) {
	if !trusted(m.TokenEndpoint) {
		return nil, Identity{}, errors.New("untrusted token endpoint")
	}
	if old.RefreshToken == "" {
		return nil, Identity{}, ErrReauthorize
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, s.HTTP)
	expired := *old
	expired.Expiry = time.Unix(1, 0)
	t, e := oauthConfig(m, clientID, "", nil).TokenSource(ctx, &expired).Token()
	if e != nil {
		if ctx.Err() != nil {
			return nil, Identity{}, ctx.Err()
		}
		return nil, Identity{}, tokenError(e)
	}
	if t.RefreshToken == "" {
		t.RefreshToken = old.RefreshToken
	}
	return s.validateToken(ctx, m, clientID, t)
}
func (s *Service) validateToken(ctx context.Context, m Metadata, clientID string, t *oauth2.Token) (*oauth2.Token, Identity, error) {
	if !strings.EqualFold(t.TokenType, "Bearer") || t.AccessToken == "" {
		return nil, Identity{}, errors.New("SSO did not return a bearer access token")
	}
	id, e := s.Verify(ctx, m, clientID, t.AccessToken)
	if e != nil {
		return nil, Identity{}, e
	}
	if t.Expiry.IsZero() || id.Expires.Before(t.Expiry) {
		t.Expiry = id.Expires
	}
	id.Expires = t.Expiry
	return t, id, nil
}
