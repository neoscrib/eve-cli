package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type Identity struct {
	ID      string    `json:"character_id"`
	Name    string    `json:"character_name"`
	Scopes  []string  `json:"scopes"`
	Expires time.Time `json:"expires_at"`
	Owner   string    `json:"-"`
}
type claims struct {
	jwt.RegisteredClaims
	Name   string   `json:"name"`
	Scopes []string `json:"scp"`
	Owner  string   `json:"owner"`
}
type jwk struct{ Kty, Use, Alg, Kid, N, E string }

func (s *Service) Verify(ctx context.Context, m Metadata, clientID, raw string) (Identity, error) {
	var keys struct {
		Keys []jwk `json:"keys"`
	}
	if e := s.getJSON(ctx, m.JWKSURI, &keys); e != nil {
		return Identity{}, e
	}
	c := &claims{}
	_, e := jwt.ParseWithClaims(raw, c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if kid == "" {
			return nil, errors.New("missing signing key")
		}
		for _, k := range keys.Keys {
			if k.Kid != kid || k.Kty != "RSA" || (k.Use != "" && k.Use != "sig") || (k.Alg != "" && k.Alg != "RS256") {
				continue
			}
			n, e1 := base64.RawURLEncoding.DecodeString(k.N)
			ex, e2 := base64.RawURLEncoding.DecodeString(k.E)
			if e1 != nil || e2 != nil || len(n) < 256 || len(ex) == 0 || len(ex) > 4 {
				return nil, errors.New("invalid RSA signing key")
			}
			exp := new(big.Int).SetBytes(ex).Int64()
			if exp < 3 || exp > 2147483647 || exp%2 == 0 {
				return nil, errors.New("invalid RSA exponent")
			}
			return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exp)}, nil
		}
		return nil, errors.New("unknown SSO signing key")
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithAudience(clientID), jwt.WithTimeFunc(s.Now))
	if e != nil {
		return Identity{}, errors.New("SSO access token signature or claims are invalid")
	}
	if c.Issuer != "https://login.eveonline.com" && c.Issuer != "https://login.eveonline.com/" && c.Issuer != "login.eveonline.com" {
		return Identity{}, errors.New("unexpected SSO token issuer")
	}
	audienceOK := false
	for _, a := range c.Audience {
		if a == "EVE Online" {
			audienceOK = true
		}
	}
	if !audienceOK {
		return Identity{}, errors.New("SSO token is missing EVE Online audience")
	}
	if !strings.HasPrefix(c.Subject, "CHARACTER:EVE:") {
		return Identity{}, errors.New("invalid SSO character subject")
	}
	id := strings.TrimPrefix(c.Subject, "CHARACTER:EVE:")
	n, e := strconv.ParseInt(id, 10, 64)
	if e != nil || n <= 0 || strconv.FormatInt(n, 10) != id || c.Name == "" {
		return Identity{}, errors.New("invalid SSO character identity")
	}
	return Identity{ID: id, Name: c.Name, Scopes: c.Scopes, Expires: c.ExpiresAt.Time, Owner: c.Owner}, nil
}
