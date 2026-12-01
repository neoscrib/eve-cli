package esi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const MaxResponseBytes = 32 << 20

type Response struct {
	Status int
	Header http.Header
	Body   []byte
}
type cacheEntry struct {
	Response Response
	Expires  time.Time
}
type Client struct {
	HTTP  *http.Client
	mu    sync.Mutex
	cache map[string]cacheEntry
}

func New(timeout time.Duration) *Client {
	return &Client{HTTP: &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second, MaxIdleConns: 20, MaxIdleConnsPerHost: 10}, CheckRedirect: func(req *http.Request, via []*http.Request) error { return fmt.Errorf("redirect refused") }}, cache: map[string]cacheEntry{}}
}
func Trusted(u *url.URL) bool {
	return u.Scheme == "https" && u.Host == "esi.evetech.net" && u.User == nil && u.Fragment == ""
}
func (c *Client) Do(ctx context.Context, r Request, noCache bool) (Response, error) {
	u, e := url.Parse(r.URL)
	if e != nil || !Trusted(u) {
		return Response{}, fmt.Errorf("request must target https://esi.evetech.net")
	}
	var representation bytes.Buffer
	r.Header.Write(&representation)
	key := r.Method + " " + r.URL + " " + representation.String()
	// Private requests are deliberately excluded from the in-memory cache.
	cacheable := r.Method == "GET" && !noCache && r.Header.Get("Authorization") == "" && r.Header.Get("Cookie") == ""
	var cached cacheEntry
	var found bool
	if cacheable {
		c.mu.Lock()
		cached, found = c.cache[key]
		c.mu.Unlock()
		if found && time.Now().Before(cached.Expires) {
			return cloneResponse(cached.Response), nil
		}
	}
	for attempt := 0; attempt < 3; attempt++ {
		req, e := http.NewRequestWithContext(ctx, r.Method, r.URL, bytes.NewReader(r.Body))
		if e != nil {
			return Response{}, e
		}
		req.Header = r.Header.Clone()
		if cacheable && found && cached.Response.Header.Get("ETag") != "" {
			req.Header.Set("If-None-Match", cached.Response.Header.Get("ETag"))
		}
		resp, e := c.HTTP.Do(req)
		if e != nil {
			return Response{}, &TransportError{Message: "ESI transport failed"}
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
		resp.Body.Close()
		if e != nil {
			return Response{}, &TransportError{Message: "reading ESI response failed"}
		}
		if len(b) > MaxResponseBytes {
			return Response{}, fmt.Errorf("response exceeds %d bytes", MaxResponseBytes)
		}
		out := Response{resp.StatusCode, resp.Header.Clone(), b}
		if resp.StatusCode == 304 {
			if !cacheable || !found {
				return out, fmt.Errorf("304 without a validated cache entry")
			}
			return cloneResponse(cached.Response), nil
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if cacheable && !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") && resp.Header.Get("Vary") != "*" {
				entry := cacheEntry{Response: cloneResponse(out)}
				if expires, e := http.ParseTime(resp.Header.Get("Expires")); e == nil {
					entry.Expires = expires
				}
				for _, directive := range strings.Split(resp.Header.Get("Cache-Control"), ",") {
					if strings.HasPrefix(strings.TrimSpace(directive), "max-age=") {
						seconds, _ := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(directive), "max-age="))
						if seconds > 0 {
							entry.Expires = time.Now().Add(time.Duration(seconds) * time.Second)
						}
					}
				}
				if strings.Contains(resp.Header.Get("Cache-Control"), "no-cache") {
					entry.Expires = time.Time{}
				}
				c.mu.Lock()
				if c.cache == nil {
					c.cache = map[string]cacheEntry{}
				}
				c.cache[key] = entry
				c.mu.Unlock()
			}
			return out, nil
		}
		retry := r.Method == "GET" && (resp.StatusCode == 420 || resp.StatusCode == 429 || resp.StatusCode >= 500)
		if !retry || attempt == 2 {
			return out, &APIError{Method: r.Method, Status: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
		}
		delay := time.Duration(1<<attempt)*time.Second + time.Duration(rand.IntN(250))*time.Millisecond
		if h := resp.Header.Get("Retry-After"); h != "" {
			if seconds, e := strconv.Atoi(h); e == nil && seconds >= 0 {
				delay = time.Duration(seconds) * time.Second
			} else if date, e := http.ParseTime(h); e == nil {
				delay = time.Until(date)
			}
		}
		if delay > 60*time.Second {
			return out, &APIError{Method: r.Method, Status: resp.StatusCode, RetryAfter: delay.Round(time.Second).String()}
		}
		if delay < 0 {
			delay = 0
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return out, ctx.Err()
		case <-timer.C:
		}
	}
	return Response{}, fmt.Errorf("request failed")
}
func cloneResponse(r Response) Response {
	return Response{r.Status, r.Header.Clone(), append([]byte(nil), r.Body...)}
}
