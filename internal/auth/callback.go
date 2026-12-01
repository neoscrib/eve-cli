package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"golang.org/x/oauth2"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type LoginResult struct {
	Token    *oauth2.Token
	Identity Identity
}

func CallbackURI(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() == "" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") {
		return nil, errors.New("redirect_uri must be a registered HTTP loopback URL with explicit port, e.g. http://127.0.0.1:42832/callback")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("redirect_uri must have a port between 1 and 65535")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

var errAuthorizationDenied = errors.New("SSO authorization was denied")

func CallbackCode(raw, redirect, state string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil {
		return "", errors.New("invalid callback URL")
	}
	expected, e := CallbackURI(redirect)
	if e != nil {
		return "", e
	}
	if u.Scheme != expected.Scheme || u.Host != expected.Host || u.EscapedPath() != expected.EscapedPath() || u.User != nil || u.Fragment != "" {
		return "", errors.New("callback URL does not match redirect_uri")
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil || len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
		return "", errors.New("OAuth state mismatch; login cancelled")
	}
	if q.Get("error") != "" {
		return "", errAuthorizationDenied
	}
	if len(q["code"]) != 1 || q.Get("code") == "" {
		return "", errors.New("callback does not contain one authorization code")
	}
	return q.Get("code"), nil
}

// OpenBrowser invokes a fixed platform browser launcher without a shell.
func OpenBrowser(raw string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", raw)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", raw)
	default:
		cmd = exec.Command("xdg-open", raw)
	}
	if e := cmd.Start(); e != nil {
		return errors.New("browser could not be opened")
	}
	go cmd.Wait()
	return nil
}

// Login waits on a loopback listener, or accepts a pasted callback URL in manual mode.
// Show receives only the authorization URL, never a code or verifier.
func (s *Service) Login(ctx context.Context, clientID, redirect string, scopes []string, manual, noBrowser bool, in io.Reader, show func(string)) (*LoginResult, error) {
	m, e := s.Discover(ctx)
	if e != nil {
		return nil, e
	}
	a, e := Begin(m, clientID, redirect, scopes)
	if e != nil {
		return nil, e
	}
	var code string
	if manual {
		show(a.URL)
		if !noBrowser {
			_ = OpenBrowser(a.URL)
		}
		raw, err := readCallback(ctx, in)
		if err != nil {
			return nil, err
		}
		code, e = CallbackCode(raw, redirect, a.State)
	} else {
		u, _ := CallbackURI(redirect)
		listener, err := net.Listen("tcp", u.Host)
		if err != nil {
			return nil, errors.New("cannot listen on registered loopback address; close the conflicting process or retry with --manual")
		}
		defer listener.Close()
		type callbackResult struct {
			code string
			err  error
		}
		result := make(chan callbackResult, 1)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Security-Policy", "default-src 'none'")
			if r.Method != "GET" || r.URL.Path != u.Path || r.Host != u.Host {
				http.Error(w, "Invalid callback", 400)
				return
			}
			full := *u
			full.RawQuery = r.URL.RawQuery
			c, err := CallbackCode(full.String(), redirect, a.State)
			if err != nil {
				if errors.Is(err, errAuthorizationDenied) {
					select {
					case result <- callbackResult{err: err}:
					default:
					}
				}
				http.Error(w, "Authorization callback rejected. Return to the CLI to retry.", 400)
				return
			}
			select {
			case result <- callbackResult{code: c}:
				fmt.Fprintln(w, "EVE login received. You can close this window.")
			default:
				http.Error(w, "Callback already received", 409)
			}
		})
		server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second}
		defer server.Close()
		serverErr := make(chan error, 1)
		go func() { serverErr <- server.Serve(listener) }()
		show(a.URL)
		if !noBrowser {
			_ = OpenBrowser(a.URL)
		}
		select {
		case received := <-result:
			code = received.code
			e = received.err
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-serverErr:
			return nil, errors.New("callback listener stopped")
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = server.Shutdown(shutdownCtx)
		cancel()

	}
	if e != nil {
		return nil, e
	}
	t, id, e := s.Exchange(ctx, m, clientID, redirect, code, a.Verifier)
	if e != nil {
		return nil, e
	}
	return &LoginResult{Token: t, Identity: id}, nil
}

func readCallback(ctx context.Context, in io.Reader) (string, error) {
	type result struct {
		raw string
		err error
	}
	done := make(chan result, 1)
	go func() {
		b := make([]byte, 0, 4096)
		one := make([]byte, 1)
		for len(b) < 16384 {
			n, e := in.Read(one)
			if n > 0 {
				if one[0] == '\n' {
					done <- result{raw: strings.TrimSpace(string(b))}
					return
				}
				b = append(b, one[0])
			}
			if e != nil {
				if e != io.EOF {
					done <- result{err: errors.New("reading callback failed")}
				} else {
					done <- result{raw: strings.TrimSpace(string(b))}
				}
				return
			}
			select {
			case <-ctx.Done():
				return
			default:
			}
		}
		done <- result{err: errors.New("callback URL too long")}
	}()
	select {
	case r := <-done:
		return r.raw, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
