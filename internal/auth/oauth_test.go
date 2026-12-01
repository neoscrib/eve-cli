package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fixture struct {
	service  *Service
	key      *rsa.PrivateKey
	now      time.Time
	metadata Metadata
	handler  func(http.ResponseWriter, *http.Request)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	f := &fixture{key: key, now: time.Now().Truncate(time.Second), metadata: Metadata{Issuer: "https://login.eveonline.com", AuthorizationEndpoint: "https://login.eveonline.com/authorize", TokenEndpoint: "https://login.eveonline.com/token", JWKSURI: "https://login.eveonline.com/keys"}}
	f.service = NewService(time.Second)
	f.service.Now = func() time.Time { return f.now }
	f.service.HTTP.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(f.metadata)
		case "/keys":
			json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "test-key", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
		default:
			if f.handler != nil {
				f.handler(w, r)
			} else {
				w.WriteHeader(404)
			}
		}
		return w.Result(), nil
	})
	return f
}
func (f *fixture) claims() claims {
	return claims{RegisteredClaims: jwt.RegisteredClaims{Issuer: f.metadata.Issuer, Subject: "CHARACTER:EVE:12345678", Audience: jwt.ClaimStrings{"test-client", "EVE Online"}, ExpiresAt: jwt.NewNumericDate(f.now.Add(time.Hour))}, Name: "Test Pilot", Scopes: []string{"esi-skills.read_skills.v1"}, Owner: "synthetic-owner"}
}
func (f *fixture) sign(t *testing.T, c claims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	token.Header["kid"] = "test-key"
	raw, e := token.SignedString(f.key)
	if e != nil {
		t.Fatal(e)
	}
	return raw
}
func TestJWTValidation(t *testing.T) {
	f := newFixture(t)
	id, e := f.service.Verify(context.Background(), f.metadata, "test-client", f.sign(t, f.claims()))
	if e != nil || id.ID != "12345678" || id.Name != "Test Pilot" {
		t.Fatalf("%+v %v", id, e)
	}
	for _, mutation := range []func(*claims){func(c *claims) { c.Issuer = "https://attacker.example" }, func(c *claims) { c.Audience = jwt.ClaimStrings{"EVE Online"} }, func(c *claims) { c.Audience = jwt.ClaimStrings{"test-client"} }, func(c *claims) { c.ExpiresAt = jwt.NewNumericDate(f.now.Add(-time.Second)) }, func(c *claims) { c.ExpiresAt = nil }, func(c *claims) { c.Subject = "CHARACTER:EVE:../bad" }, func(c *claims) { c.Name = "" }} {
		c := f.claims()
		mutation(&c)
		if _, e := f.service.Verify(context.Background(), f.metadata, "test-client", f.sign(t, c)); e == nil {
			t.Fatal("accepted invalid claims")
		}
	}
	raw := f.sign(t, f.claims())
	parts := strings.Split(raw, ".")
	parts[2] = base64.RawURLEncoding.EncodeToString([]byte("forged"))
	if _, e := f.service.Verify(context.Background(), f.metadata, "test-client", strings.Join(parts, ".")); e == nil {
		t.Fatal("forgery accepted")
	}
	hs, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, f.claims()).SignedString([]byte("fake"))
	if _, e := f.service.Verify(context.Background(), f.metadata, "test-client", hs); e == nil {
		t.Fatal("HS256 accepted")
	}
}
func TestPKCEAndCallback(t *testing.T) {
	f := newFixture(t)
	redirect := "http://127.0.0.1:42832/callback"
	a, e := Begin(f.metadata, "test-client", redirect, []string{"test-scope"})
	if e != nil {
		t.Fatal(e)
	}
	b, _ := Begin(f.metadata, "test-client", redirect, nil)
	u, _ := url.Parse(a.URL)
	q := u.Query()
	if a.State == b.State || a.Verifier == b.Verifier || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") != oauth2.S256ChallengeFromVerifier(a.Verifier) {
		t.Fatal("PKCE invalid")
	}
	raw := redirect + "?code=test-code&state=" + a.State
	code, e := CallbackCode(raw, redirect, a.State)
	if e != nil || code != "test-code" {
		t.Fatal(e)
	}
	for _, bad := range []string{redirect + "?code=secret&state=wrong", redirect + "?code=secret&state=" + a.State + "&state=" + a.State, "http://evil.example/callback?code=secret&state=" + a.State, redirect + "?error=denied&state=" + a.State, redirect + "?code=x&code=y&state=" + a.State} {
		if _, e := CallbackCode(bad, redirect, a.State); e == nil || strings.Contains(e.Error(), "secret") {
			t.Fatalf("invalid callback handling: %v", e)
		}
	}
}
func TestExchangeAndRefresh(t *testing.T) {
	f := newFixture(t)
	raw := f.sign(t, f.claims())
	var count atomic.Int32
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		r.ParseForm()
		if r.Form.Get("client_id") != "test-client" || r.Header.Get("Authorization") != "" {
			t.Error("native client authentication invalid")
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code_verifier") != "test-verifier" {
				t.Error("verifier missing")
			}
		case "refresh_token":
			if r.Form.Get("refresh_token") != "old-refresh" {
				t.Error("refresh missing")
			}
		default:
			t.Error("unexpected grant")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": raw, "refresh_token": "rotated-refresh", "token_type": "Bearer", "expires_in": 3600})
	}
	m, e := f.service.Discover(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	token, id, e := f.service.Exchange(context.Background(), m, "test-client", "http://127.0.0.1:42832/callback", "test-code", "test-verifier")
	if e != nil || id.ID != "12345678" || token.RefreshToken != "rotated-refresh" {
		t.Fatal(e)
	}
	token, _, e = f.service.Refresh(context.Background(), m, "test-client", &oauth2.Token{RefreshToken: "old-refresh"})
	if e != nil || token.RefreshToken != "rotated-refresh" || count.Load() != 2 {
		t.Fatal(e)
	}
}
func TestRevocationErrorsRedacted(t *testing.T) {
	f := newFixture(t)
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":"invalid_grant","error_description":"secret-refresh-token"}`)
	}
	_, _, e := f.service.Refresh(context.Background(), f.metadata, "test-client", &oauth2.Token{RefreshToken: "secret-refresh-token"})
	if e != ErrReauthorize || strings.Contains(e.Error(), "secret") {
		t.Fatal(e)
	}
}
func TestMetadataTrust(t *testing.T) {
	f := newFixture(t)
	f.metadata.TokenEndpoint = "https://evil.example/token"
	if _, e := f.service.Discover(context.Background()); e == nil {
		t.Fatal("untrusted endpoint accepted")
	}
	for _, s := range []string{"http://login.eveonline.com/token", "https://login.eveonline.com@evil.example/token", "https://login.eveonline.com:443/token"} {
		if trusted(s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"http://localhost:1234/callback", "https://127.0.0.1:1234/callback", "http://127.0.0.1/callback", "http://127.0.0.1:1234/callback?x=1"} {
		if _, e := CallbackURI(s); e == nil {
			t.Fatal(s)
		}
	}
}
func TestManualLogin(t *testing.T) {
	f := newFixture(t)
	raw := f.sign(t, f.claims())
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"synthetic-refresh","token_type":"Bearer","expires_in":3600}`, raw)
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	result, e := f.service.Login(context.Background(), "test-client", "http://127.0.0.1:42832/callback", nil, true, true, reader, func(raw string) {
		u, _ := url.Parse(raw)
		go fmt.Fprintf(writer, "http://127.0.0.1:42832/callback?code=fake-code&state=%s\n", u.Query().Get("state"))
	})
	if e != nil || result.Identity.ID != "12345678" {
		t.Fatal(e)
	}
}

func TestManualLoginCancellation(t *testing.T) {
	f := newFixture(t)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	_, e := f.service.Login(ctx, "test-client", "http://127.0.0.1:42832/callback", nil, true, true, reader, func(string) { cancel() })
	if e != context.Canceled {
		t.Fatal(e)
	}
}

func TestLoopbackLoginAndRejectedState(t *testing.T) {
	f := newFixture(t)
	raw := f.sign(t, f.claims())
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"synthetic-refresh","token_type":"Bearer","expires_in":3600}`, raw)
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	redirect := "http://" + listener.Addr().String() + "/callback"
	listener.Close()
	callbackDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, e := f.service.Login(ctx, "test-client", redirect, nil, false, true, nil, func(raw string) {
		u, _ := url.Parse(raw)
		go func() {
			client := &http.Client{Timeout: time.Second}
			resp, err := client.Get(redirect + "?code=synthetic-code&state=wrong")
			if err != nil {
				callbackDone <- err
				return
			}
			resp.Body.Close()
			if resp.StatusCode != 400 {
				callbackDone <- fmt.Errorf("bad state returned %d", resp.StatusCode)
				return
			}
			resp, err = client.Get(redirect + "?code=synthetic-code&state=" + u.Query().Get("state"))
			if err != nil {
				callbackDone <- err
				return
			}
			resp.Body.Close()
			callbackDone <- nil
		}()
	})
	if e != nil {
		t.Fatal(e)
	}
	if result.Identity.ID != "12345678" {
		t.Fatal(result.Identity)
	}
	if e := <-callbackDone; e != nil {
		t.Fatal(e)
	}
	// The listener must be released after login.
	u, _ := url.Parse(redirect)
	listener, e = net.Listen("tcp", u.Host)
	if e != nil {
		t.Fatal("callback listener leaked", e)
	}
	listener.Close()
}
