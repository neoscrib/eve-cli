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
	"sync"
	"time"
)

const MaxResponseBytes = 32 << 20

type Response struct {
	Status int
	Header http.Header
	Body   []byte
}
type Client struct {
	HTTP     *http.Client
	mu       sync.Mutex
	cache    map[string]cacheEntry
	clock    func() time.Time
	revision uint64
	rate     rateControl
	wait     func(context.Context, time.Duration) error // deterministic backoff tests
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
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	key := cacheKey(r, u)
	controls := cacheControls(r.Header)
	cacheable := canCacheRequest(r, noCache, controls)
	var cached cacheEntry
	var found bool
	if cacheable {
		c.mu.Lock()
		cached, found = c.cache[key]
		c.mu.Unlock()
		now := c.now()
		if found && cached.fresh(now, r.Header, controls) {
			return cached.response(now), nil
		}
	}
	for attempt := 0; attempt < 3; attempt++ {
		req, e := http.NewRequestWithContext(ctx, r.Method, r.URL, bytes.NewReader(r.Body))
		if e != nil {
			return Response{}, e
		}
		req.Header = r.Header.Clone()
		if req.Header == nil {
			req.Header = http.Header{}
		}
		conditional := false
		if cacheable && found {
			if tag := cached.Response.Header.Get("ETag"); tag != "" {
				req.Header.Set("If-None-Match", tag)
				conditional = true
			} else if modified := cached.Response.Header.Get("Last-Modified"); modified != "" {
				if _, err := http.ParseTime(modified); err == nil {
					req.Header.Set("If-Modified-Since", modified)
					conditional = true
				}
			}
		}
		release, e := c.acquire(ctx, r, u)
		if e != nil {
			return Response{}, e
		}
		sent := c.now()
		resp, e := c.HTTP.Do(req)
		if e != nil {
			release()
			if err := ctx.Err(); err != nil {
				return Response{}, err
			}
			return Response{}, &TransportError{Message: "ESI transport failed"}
		}
		c.rate.observe(r, u, resp.StatusCode, resp.Header, c.now())
		b, e := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
		resp.Body.Close()
		release()
		received := c.now()
		if e != nil {
			return Response{}, &TransportError{Message: "reading ESI response failed"}
		}
		if len(b) > MaxResponseBytes {
			return Response{}, fmt.Errorf("response exceeds %d bytes", MaxResponseBytes)
		}
		out := Response{resp.StatusCode, resp.Header.Clone(), b}
		if resp.StatusCode == 304 {
			if !conditional {
				return out, fmt.Errorf("304 without a validated cache entry")
			}
			merged, err := revalidatedResponse(cached.Response, out)
			if err != nil {
				c.saveCache(key, cacheEntry{}, false, cached.revision)
				return out, err
			}
			entry, store := newCacheEntry(merged, sent, received)
			c.saveCache(key, entry, store, cached.revision)
			return entry.response(received), nil
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if cacheable {
				entry, store := newCacheEntry(out, sent, received)
				c.saveCache(key, entry, store, 0)
			}
			return out, nil
		}
		retry := r.Method == "GET" && (resp.StatusCode == 420 || resp.StatusCode == 429 || resp.StatusCode >= 500)
		serverDelay, hasDelay := retryDelay(resp.StatusCode, resp.Header, received)
		guidance := ""
		if hasDelay {
			guidance = roundedDelay(serverDelay)
		}
		if !retry || attempt == 2 {
			return out, &APIError{Method: r.Method, Status: resp.StatusCode, RetryAfter: guidance}
		}
		delay := time.Duration(1<<attempt)*time.Second + time.Duration(rand.IntN(250))*time.Millisecond
		if hasDelay {
			delay = serverDelay
		}
		if delay > maxRateWait {
			return out, &APIError{Method: r.Method, Status: resp.StatusCode, RetryAfter: roundedDelay(delay)}
		}
		if err := c.pause(ctx, delay); err != nil {
			return out, err
		}
	}
	return Response{}, fmt.Errorf("request failed")
}
func cloneResponse(r Response) Response {
	headers := r.Header.Clone()
	if headers == nil {
		headers = http.Header{}
	}
	return Response{r.Status, headers, append([]byte(nil), r.Body...)}
}
