package esi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type rewriteTransport struct {
	target *url.URL
	inner  http.RoundTripper
}

func (r rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	u := *req.URL
	u.Scheme = r.target.Scheme
	u.Host = r.target.Host
	copy.URL = &u
	return r.inner.RoundTrip(copy)
}
func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL)
	c := New(time.Second)
	c.HTTP.Transport = rewriteTransport{u, http.DefaultTransport}
	return c
}
func request(method string) Request {
	return Request{Method: method, URL: "https://esi.evetech.net/status", Header: http.Header{"X-Compatibility-Date": {"2026-08-18"}}}
}
func TestCache304(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		io.WriteString(w, `{"ok":true}`)
	})
	for range 2 {
		r, e := c.Do(context.Background(), request("GET"), false)
		if e != nil || string(r.Body) != `{"ok":true}` {
			t.Fatalf("%s %v", r.Body, e)
		}
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}
func TestFreshCacheConcurrent(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Cache-Control", "max-age=60")
		io.WriteString(w, `[]`)
	})
	if _, e := c.Do(context.Background(), request("GET"), false); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			res, e := c.Do(context.Background(), request("GET"), false)
			if e != nil {
				t.Error(e)
			}
			res.Body[0] = 'x'
			res.Header.Set("Test", "mutated")
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	res, _ := c.Do(context.Background(), request("GET"), false)
	if string(res.Body) != "[]" || res.Header.Get("Test") != "" {
		t.Fatal("cache mutation")
	}
	c.Do(context.Background(), request("GET"), true)
	if calls.Load() != 2 {
		t.Fatal("no-cache ignored")
	}
}
func TestRetriesAndWrites(t *testing.T) {
	for _, status := range []int{420, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) < 3 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(status)
					return
				}
				io.WriteString(w, `[]`)
			})
			if _, e := c.Do(context.Background(), request("GET"), true); e != nil || calls.Load() != 3 {
				t.Fatalf("%d %v", calls.Load(), e)
			}
			calls.Store(0)
			if _, e := c.Do(context.Background(), request("POST"), true); e == nil || calls.Load() != 1 {
				t.Fatal("write retried")
			}
		})
	}
}
func TestSafety(t *testing.T) {
	c := New(time.Second)
	for _, u := range []string{"http://esi.evetech.net/status", "https://evil.example/status", "https://esi.evetech.net@evil.example/status", "https://esi.evetech.net:443/status"} {
		r := request("GET")
		r.URL = u
		if _, e := c.Do(context.Background(), r, false); e == nil {
			t.Errorf("accepted %s", u)
		}
	}
	c = testClient(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "https://evil.example", 302) })
	if _, e := c.Do(context.Background(), request("GET"), true); e == nil {
		t.Fatal("redirect followed")
	}
}
func TestPrivateNoCache(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Cache-Control", "max-age=3600")
		io.WriteString(w, `[]`)
	})
	r := request("GET")
	r.Header.Set("Authorization", "Bearer test-fixture")
	for range 2 {
		c.Do(context.Background(), r, false)
	}
	if calls.Load() != 2 {
		t.Fatal("private response cached")
	}
}
func TestRetryCancellation(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Retry-After", "20"); w.WriteHeader(429) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, e := c.Do(ctx, request("GET"), true)
	if e == nil || !strings.Contains(e.Error(), "deadline") {
		t.Fatal(e)
	}
}
