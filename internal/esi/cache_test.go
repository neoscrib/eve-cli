package esi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A controllable clock keeps age/expiry tests independent of wall-clock sleeps.
func cacheClock(c *Client) func(time.Duration) {
	var nanos atomic.Int64
	nanos.Store(time.Now().UTC().Truncate(time.Second).UnixNano())
	c.clock = func() time.Time { return time.Unix(0, nanos.Load()).UTC() }
	return func(elapsed time.Duration) { nanos.Add(int64(elapsed)) }
}

func TestCache304RefreshesHeadersFreshnessAndAge(t *testing.T) {
	var calls atomic.Int32
	var c *Client
	c = testClient(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Date", c.now().Format(http.TimeFormat))
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("X-Pages", "1")
		w.Header().Set("Cache-Control", "max-age=0")
		if calls.Add(1) == 2 {
			if req.Header.Get("If-None-Match") != `"v1"` {
				t.Error("missing ETag validation")
			}
			w.Header().Set("ETag", `W/"v1"`)
			w.Header().Set("Cache-Control", `PUBLIC, Max-Age="120"`)
			w.Header().Set("Age", "10")
			w.Header().Set("X-Pages", "3")
			w.Header().Set("Content-Language", "de")
			w.WriteHeader(304)
			return
		}
		io.WriteString(w, `[{"id":9223372036854775807}]`)
	})
	advance := cacheClock(c)
	for range 2 {
		res, err := c.Do(context.Background(), request("GET"), false)
		if err != nil || res.Status != 200 || string(res.Body) != `[{"id":9223372036854775807}]` {
			t.Fatal(res, err)
		}
	}
	advance(5 * time.Second)
	res, err := c.Do(context.Background(), request("GET"), false)
	if err != nil || calls.Load() != 2 || res.Header.Get("ETag") != `W/"v1"` || res.Header.Get("X-Pages") != "3" || res.Header.Get("Content-Language") != "de" || res.Header.Get("Age") != "15" {
		t.Fatal("304 did not refresh the stored representation", res, calls.Load(), err)
	}
}

func TestCacheFreshnessContracts(t *testing.T) {
	for _, tt := range []struct {
		name, control, age                 string
		dateAge, expiresIn, advance, delay time.Duration
		fresh                              bool
	}{
		{name: "fresh max-age", control: "max-age=60", age: "20", advance: 10 * time.Second, fresh: true},
		{name: "stale Age", control: "max-age=60", age: "60"},
		{name: "stale Date", control: "max-age=60", dateAge: 2 * time.Minute},
		{name: "response delay", control: "max-age=20", age: "18", delay: 5 * time.Second},
		{name: "fresh Expires", expiresIn: time.Minute, age: "20", advance: 30 * time.Second, fresh: true},
		{name: "stale Expires", expiresIn: time.Minute, age: "20", advance: 50 * time.Second},
		{name: "quoted mixed case", control: `PuBliC, MAX-AGE="60"`, fresh: true},
		{name: "duplicate lifetime", control: "max-age=60, max-age=120"},
		{name: "invalid lifetime overrides Expires", control: "max-age=oops", expiresIn: time.Hour},
		{name: "negative lifetime", control: "max-age=-1"},
		{name: "malformed age", control: "max-age=60", age: "invalid"},
		{name: "quoted age", control: "max-age=60", age: `"0"`},
		{name: "huge Age", control: "max-age=60", age: "99999999999999999999999999999999999"},
		{name: "huge lifetime", control: "max-age=99999999999999999999999999999999999", fresh: true},
		{name: "response no-cache", control: `max-age=60, No-Cache="ETag"`},
		{name: "quoted extension cannot inject lifetime", control: `extension="x,max-age=60,y"`},
		{name: "quoted extension cannot disable caching", control: `max-age=60, extension="x,no-cache,y"`, fresh: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			var c *Client
			var advance func(time.Duration)
			c = testClient(t, func(w http.ResponseWriter, req *http.Request) {
				call := calls.Add(1)
				date := c.now().Add(-tt.dateAge)
				w.Header().Set("Date", date.Format(http.TimeFormat))
				w.Header().Set("Cache-Control", tt.control)
				w.Header().Set("ETag", `"same"`)
				if tt.expiresIn != 0 {
					w.Header().Set("Expires", date.Add(tt.expiresIn).Format(http.TimeFormat))
				}
				if tt.age != "" {
					w.Header().Set("Age", tt.age)
				}
				if call == 1 && tt.delay != 0 {
					advance(tt.delay)
				}
				if call == 2 {
					if req.Header.Get("If-None-Match") != `"same"` {
						t.Error("stale entry not conditionally validated")
					}
					w.WriteHeader(304)
					return
				}
				io.WriteString(w, `[]`)
			})
			advance = cacheClock(c)
			if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
				t.Fatal(err)
			}
			advance(tt.advance)
			if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
				t.Fatal(err)
			}
			want := int32(2)
			if tt.fresh {
				want = 1
			}
			if calls.Load() != want {
				t.Fatal("wrong cache freshness", calls.Load(), want)
			}
		})
	}
}

func TestCacheRequestRevalidationAndBypass(t *testing.T) {
	for _, control := range []string{"no-cache", "max-age=0", "max-age=5", "min-fresh=60", "pragma"} {
		t.Run(control, func(t *testing.T) {
			var calls atomic.Int32
			var c *Client
			c = testClient(t, func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Date", c.now().Format(http.TimeFormat))
				w.Header().Set("Cache-Control", "max-age=60")
				w.Header().Set("ETag", `"v1"`)
				if calls.Add(1) == 2 {
					if req.Header.Get("If-None-Match") != `"v1"` {
						t.Error("request directive ignored or validator lost")
					}
					w.WriteHeader(304)
					return
				}
				io.WriteString(w, `[]`)
			})
			advance := cacheClock(c)
			if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
				t.Fatal(err)
			}
			advance(10 * time.Second)
			req := request("GET")
			if control == "pragma" {
				req.Header.Set("Pragma", "no-cache")
			} else {
				req.Header.Set("Cache-Control", control)
			}
			if _, err := c.Do(context.Background(), req, false); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 2 {
				t.Fatal("revalidation did not update the reusable entry", calls.Load())
			}
		})
	}
	for _, kind := range []string{"flag", "request no-store", "authorization", "cookie", "range", "conditional"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, req *http.Request) {
				calls.Add(1)
				if req.Header.Get("If-None-Match") != "" {
					t.Error("cache validator added to a bypassed request")
				}
				w.Header().Set("Cache-Control", "max-age=60")
				w.Header().Set("ETag", `"v1"`)
				io.WriteString(w, `[]`)
			})
			cacheClock(c)
			base := request("GET")
			if _, err := c.Do(context.Background(), base, false); err != nil {
				t.Fatal(err)
			}
			req := request("GET")
			switch kind {
			case "request no-store":
				req.Header.Set("Cache-Control", "no-store")
			case "authorization":
				req.Header.Set("Authorization", "Bearer synthetic")
			case "cookie":
				req.Header.Set("Cookie", "synthetic=value")
			case "range":
				req.Header.Set("Range", "bytes=0-1")
			case "conditional":
				req.Header.Set("If-Modified-Since", time.Now().UTC().Format(http.TimeFormat))
			}
			for range 2 {
				if _, err := c.Do(context.Background(), req, kind == "flag"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := c.Do(context.Background(), base, false); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 3 {
				t.Fatal("bypassed request read/wrote the cache", calls.Load())
			}
		})
	}
}

func TestCacheUnstorableResponsesEvictOldEntry(t *testing.T) {
	for _, change := range []struct{ name, value string }{{"Cache-Control", "No-Store"}, {"Cache-Control", "private"}, {"Vary", "Accept-Language, *"}, {"Vary", "Cache-Control"}, {"Vary", "Pragma"}, {"Set-Cookie", "synthetic=value"}} {
		for _, status := range []int{200, 304} {
			t.Run(change.name+change.value+http.StatusText(status), func(t *testing.T) {
				var calls atomic.Int32
				c := testClient(t, func(w http.ResponseWriter, req *http.Request) {
					call := calls.Add(1)
					w.Header().Set("Cache-Control", "max-age=60")
					w.Header().Set("ETag", `"v1"`)
					if call == 2 {
						w.Header().Set(change.name, change.value)
						w.WriteHeader(status)
						return
					}
					if call == 3 && req.Header.Get("If-None-Match") != "" {
						t.Error("unstorable response retained an entry")
					}
					io.WriteString(w, `[]`)
				})
				cacheClock(c)
				if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
					t.Fatal(err)
				}
				forced := request("GET")
				forced.Header.Set("Cache-Control", "no-cache")
				if _, err := c.Do(context.Background(), forced, false); err != nil {
					t.Fatal(err)
				}
				if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
					t.Fatal(err)
				}
				if calls.Load() != 3 {
					t.Fatal("old entry survived no-store/private/Vary change", calls.Load())
				}
			})
		}
	}
}

func TestCacheLastModifiedFallbackAndInvalid304(t *testing.T) {
	for _, kind := range []string{"modified", "unsolicited", "mismatched tag", "mismatched modified"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32
			var c *Client
			modified := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
			c = testClient(t, func(w http.ResponseWriter, req *http.Request) {
				call := calls.Add(1)
				w.Header().Set("Date", c.now().Format(http.TimeFormat))
				w.Header().Set("Cache-Control", "max-age=0")
				if kind == "mismatched tag" {
					w.Header().Set("ETag", `"v1"`)
				} else {
					w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
				}
				if kind == "unsolicited" {
					w.WriteHeader(304)
					return
				}
				if call == 2 {
					if kind == "mismatched tag" {
						w.Header().Set("ETag", `"v2"`)
					} else if req.Header.Get("If-Modified-Since") != modified.Format(http.TimeFormat) {
						t.Error("Last-Modified fallback missing")
					}
					if kind == "mismatched modified" {
						w.Header().Set("Last-Modified", modified.Add(time.Minute).Format(http.TimeFormat))
					}
					w.Header().Set("Cache-Control", "max-age=60")
					w.WriteHeader(304)
					return
				}
				if call == 3 && req.Header.Get("If-None-Match") != "" {
					t.Error("mismatched validator was retained")
				}
				io.WriteString(w, `[]`)
			})
			cacheClock(c)
			_, err := c.Do(context.Background(), request("GET"), false)
			if kind == "unsolicited" {
				if err == nil {
					t.Fatal("unsolicited 304 accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Do(context.Background(), request("GET"), false)
			if kind == "modified" {
				if err != nil {
					t.Fatal(err)
				}
				if _, err = c.Do(context.Background(), request("GET"), false); err != nil || calls.Load() != 2 {
					t.Fatal("validated Last-Modified entry not freshened", err, calls.Load())
				}
			} else {
				if err == nil {
					t.Fatal("mismatched validator accepted")
				}
				if _, err = c.Do(context.Background(), request("GET"), false); err != nil || calls.Load() != 3 {
					t.Fatal(err, calls.Load())
				}
			}
		})
	}
}

func TestCacheRepresentationKeysAndCancellation(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		w.Header().Set("Cache-Control", "max-age=60")
		w.Header().Add("Vary", "Accept-Language")
		io.WriteString(w, `[]`)
	})
	cacheClock(c)
	for i, variant := range []string{"?b=2&a=1", "?a=1&b=2", "language", "date", "?a=1&a=2", "?a=2&a=1"} {
		req := request("GET")
		if strings.HasPrefix(variant, "?") {
			req.URL += variant
		}
		if variant == "language" {
			req.Header.Set("Accept-Language", "de")
		}
		if variant == "date" {
			req.Header.Set("X-Compatibility-Date", "2026-08-19")
		}
		if _, err := c.Do(context.Background(), req, false); err != nil {
			t.Fatal(err)
		}
		want := int32(i + 1)
		if i > 0 {
			want--
		}
		if calls.Load() != want {
			t.Fatal("query normalization or representation partition failed", variant, calls.Load(), want)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	cancel()
	if _, err := c.Do(ctx, request("GET"), false); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled request served cached data", err)
	}
	if calls.Load() != before {
		t.Fatal("cancelled request reached the network")
	}
}

func TestCacheNeverStoresPartialResponsesOrAcceptsUnvalidated304(t *testing.T) {
	for _, partial := range []bool{true, false} {
		var calls atomic.Int32
		c := testClient(t, func(w http.ResponseWriter, req *http.Request) {
			call := calls.Add(1)
			w.Header().Set("Cache-Control", "max-age=60")
			if partial {
				w.Header().Set("ETag", `"slice"`)
				w.Header().Set("Content-Range", "bytes 0-1/100")
				w.WriteHeader(206)
				io.WriteString(w, `[]`)
				return
			}
			w.Header().Set("Cache-Control", "max-age=0")
			if call == 2 {
				w.WriteHeader(304)
				return
			}
			io.WriteString(w, `[]`)
		})
		cacheClock(c)
		if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
			t.Fatal(err)
		}
		_, err := c.Do(context.Background(), request("GET"), false)
		if calls.Load() != 2 || (!partial && err == nil) || (partial && err != nil) {
			t.Fatal("partial or unvalidated response was reused", partial, calls.Load(), err)
		}
	}
}

func TestDelayed304CannotReplaceANewerCacheEntry(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	c := testClient(t, func(w http.ResponseWriter, req *http.Request) {
		call := calls.Add(1)
		w.Header().Set("ETag", `"old"`)
		w.Header().Set("Cache-Control", "max-age=0")
		if call == 2 {
			close(started)
			<-release
			w.Header().Set("Cache-Control", "max-age=60")
			w.WriteHeader(304)
			return
		}
		if call == 3 {
			w.Header().Set("ETag", `"new"`)
			w.Header().Set("Cache-Control", "max-age=60")
			io.WriteString(w, `{"version":"new"}`)
			return
		}
		io.WriteString(w, `{"version":"old"}`)
	})
	c.HTTP.Timeout = 5 * time.Second
	cacheClock(c)
	if _, err := c.Do(context.Background(), request("GET"), false); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := c.Do(context.Background(), request("GET"), false); done <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("validation request did not reach the origin")
	}
	_, err := c.Do(context.Background(), request("GET"), false)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	res, err := c.Do(context.Background(), request("GET"), false)
	if err != nil || string(res.Body) != `{"version":"new"}` || calls.Load() != 3 {
		t.Fatal("delayed 304 replaced newer data", res, err, calls.Load())
	}
}

func TestCacheRevalidationAllowsNilRequestHeaders(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("ETag", `"same"`)
		if calls.Add(1) == 2 {
			if req.Header.Get("If-None-Match") != `"same"` {
				t.Error("missing validator")
			}
			w.WriteHeader(304)
			return
		}
		io.WriteString(w, `[]`)
	})
	for range 2 {
		if _, err := c.Do(context.Background(), Request{Method: "GET", URL: "https://esi.evetech.net/status"}, false); err != nil {
			t.Fatal(err)
		}
	}
}
