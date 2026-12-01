package esi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fakeRateClock(c *Client) (*time.Time, *[]time.Duration) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var waits []time.Duration
	c.clock = func() time.Time { return now }
	c.wait = func(ctx context.Context, d time.Duration) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		waits = append(waits, d)
		now = now.Add(d)
		return nil
	}
	return &now, &waits
}

func groupedRequest(method, path, group, identity string) Request {
	r := request(method)
	r.URL = "https://esi.evetech.net" + path
	r.RateGroup = group
	if identity != "" {
		r.Header.Set("Authorization", "Bearer "+identity)
	}
	return r
}

func TestErrorLimitCooldownAcrossRoutesAndCharacters(t *testing.T) {
	for _, status := range []int{200, 420} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			calls := 0
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					if status == 200 {
						w.Header().Set("X-ESI-Error-Limit-Remain", "0")
					}
					w.Header().Set("X-ESI-Error-Limit-Reset", "2")
					w.WriteHeader(status)
				}
				io.WriteString(w, `[]`)
			})
			_, waits := fakeRateClock(c)
			_, err := c.Do(context.Background(), groupedRequest("POST", "/one", "a", "fixture-one"), true)
			if (err != nil) != (status == 420) || calls != 1 {
				t.Fatal("initial request or write retries", calls, err)
			}
			if _, err := c.Do(context.Background(), groupedRequest("PUT", "/two", "b", "fixture-two"), true); err != nil {
				t.Fatal(err)
			}
			if calls != 2 || !reflect.DeepEqual(*waits, []time.Duration{2 * time.Second}) {
				t.Fatal("global reset was not honored", calls, *waits)
			}
		})
	}
}

func TestBucketCooldownIsolationAndWriteSafety(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		t.Run(method, func(t *testing.T) {
			calls := 0
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					w.Header().Set("X-Ratelimit-Group", "char-location")
					w.Header().Set("Retry-After", "2")
					w.Header().Set("X-Ratelimit-Remaining", "0")
					w.Header().Set("X-Ratelimit-Limit", "150/15m")
					w.WriteHeader(429)
				}
				io.WriteString(w, `[]`)
			})
			_, waits := fakeRateClock(c)
			if _, err := c.Do(context.Background(), groupedRequest(method, "/one", "char-location", "fixture-one"), true); err == nil || calls != 1 {
				t.Fatal("write was retried", calls, err)
			}
			for _, r := range []Request{
				groupedRequest("GET", "/two", "char-location", "fixture-two"),
				groupedRequest("GET", "/three", "other-group", "fixture-one"),
				groupedRequest("GET", "/four", "char-location", ""),
			} {
				if _, err := c.Do(context.Background(), r, true); err != nil {
					t.Fatal(err)
				}
			}
			if len(*waits) != 0 {
				t.Fatal("unrelated group/identity blocked", *waits)
			}
			if _, err := c.Do(context.Background(), groupedRequest("GET", "/five", "char-location", "fixture-one"), true); err != nil {
				t.Fatal(err)
			}
			if calls != 5 || !reflect.DeepEqual(*waits, []time.Duration{2 * time.Second}) {
				t.Fatal("bucket cooldown lost or window used instead of Retry-After", calls, *waits)
			}
		})
	}
}

func TestLearnedGroupsAndQueryIndependentFallback(t *testing.T) {
	for _, learned := range []bool{false, true} {
		t.Run(fmt.Sprint(learned), func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if learned {
					w.Header().Set("X-Ratelimit-Group", "shared")
				}
				if r.URL.Query().Get("page") == "2" {
					w.Header().Set("Retry-After", "120")
					w.WriteHeader(429)
				}
				io.WriteString(w, `[]`)
			})
			fakeRateClock(c)
			target := "/one?page=3"
			if learned {
				target = "/two?page=3"
				if _, err := c.Do(context.Background(), groupedRequest("GET", "/two", "", ""), true); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := c.Do(context.Background(), groupedRequest("GET", "/one?page=2", "", ""), true); err == nil {
				t.Fatal("expected 429")
			}
			_, err := c.Do(context.Background(), groupedRequest("GET", target, "", ""), true)
			var limit *RateLimitError
			if !errors.As(err, &limit) || limit.RetryAfter != 120*time.Second {
				t.Fatal("cooldown was not shared", err)
			}
		})
	}
}

func TestExhaustedBucketAndCacheHits(t *testing.T) {
	for _, revalidate := range []bool{false, true} {
		t.Run(fmt.Sprint(revalidate), func(t *testing.T) {
			calls := 0
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("ETag", `"fixture"`)
				if revalidate && calls == 1 {
					io.WriteString(w, `[]`)
					return
				}
				w.Header().Set("Cache-Control", "max-age=60")
				w.Header().Set("X-Ratelimit-Group", "status")
				w.Header().Set("X-Ratelimit-Remaining", "0")
				w.Header().Set("X-Ratelimit-Limit", "150/15m")
				if revalidate {
					w.WriteHeader(304)
					return
				}
				io.WriteString(w, `[]`)
			})
			now, waits := fakeRateClock(c)
			r := groupedRequest("GET", "/status", "status", "")
			for range 3 {
				if response, err := c.Do(context.Background(), r, false); err != nil || string(response.Body) != `[]` {
					t.Fatal("successful request/cache hit blocked", err)
				}
			}
			wantCalls := 1
			if revalidate {
				wantCalls = 2
			}
			r.URL = "https://esi.evetech.net/other"
			_, err := c.Do(context.Background(), r, true)
			var limit *RateLimitError
			if !errors.As(err, &limit) || limit.RetryAfter != 15*time.Minute || calls != wantCalls || len(*waits) != 0 {
				t.Fatal("exhausted bucket was sent or waited too long", err, calls, *waits)
			}
			*now = now.Add(15 * time.Minute)
			// Expired cooldowns allow network traffic again. Use the 200 case;
			// the 304 fixture intentionally requires a local cache validator.
			if !revalidate {
				if _, err := c.Do(context.Background(), r, true); err != nil || calls != wantCalls+1 {
					t.Fatal("expired cooldown retained", err, calls)
				}
			}
		})
	}
}

func TestRetryDelayParsing(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		value string
		want  time.Duration
		ok    bool
	}{
		{"0", 0, true}, {" 2 ", 2 * time.Second, true},
		{now.Add(7 * time.Second).Format(http.TimeFormat), 7 * time.Second, true},
		{now.Add(-time.Hour).Format(http.TimeFormat), 0, true},
		{"9223372036854775807999", time.Duration(math.MaxInt64/int64(time.Second)) * time.Second, true},
		{"", 0, false}, {"-1", 0, false}, {"+1", 0, false}, {"1.5", 0, false},
		{"1,2", 0, false}, {"999999999999999999invalid", 0, false},
	} {
		t.Run(tt.value, func(t *testing.T) {
			h := http.Header{"Retry-After": {tt.value}}
			got, ok := retryDelay(429, h, now)
			if got != tt.want || ok != tt.ok {
				t.Fatal(got, ok, tt.want, tt.ok)
			}
		})
	}
	h := http.Header{"Retry-After": {"0"}, "X-Esi-Error-Limit-Reset": {"5"}}
	if got, ok := retryDelay(420, h, now); !ok || got != 5*time.Second {
		t.Fatal("420 reset ignored", got, ok)
	}
	h["Retry-After"] = []string{"1", "2"}
	if _, ok := retryDelay(429, h, now); ok {
		t.Fatal("ambiguous Retry-After accepted")
	}
	if roundedDelay(time.Second+time.Nanosecond) != "2s" {
		t.Fatal("retry guidance rounded down")
	}
}

func TestMalformedRateHeadersIgnored(t *testing.T) {
	for _, h := range []http.Header{
		{"X-Esi-Error-Limit-Remain": {"0"}},
		{"X-Esi-Error-Limit-Remain": {"-1"}, "X-Esi-Error-Limit-Reset": {"2"}},
		{"X-Esi-Error-Limit-Remain": {"0"}, "X-Esi-Error-Limit-Reset": {"2", "3"}},
		{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Limit": {"150/15s"}},
		{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Limit": {"0/15m"}},
		{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Limit": {"150/0m"}},
		{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Limit": {"150/999999999999999999h"}},
		{"X-Ratelimit-Remaining": {"0", "1"}, "X-Ratelimit-Limit": {"150/15m"}},
	} {
		c := New(time.Second)
		now, _ := fakeRateClock(c)
		r := request("GET")
		u, _ := url.Parse(r.URL)
		c.rate.observe(r, u, 200, h, *now)
		if until, _ := c.rate.deadline(r, u); until.After(*now) {
			t.Fatal("malformed headers created cooldown", h, until)
		}
	}
}

func TestHugeRetryAfterNeverOverflowsOrRetries(t *testing.T) {
	for _, status := range []int{420, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			calls := 0
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Retry-After", "9223372037")
				w.WriteHeader(status)
			})
			_, waits := fakeRateClock(c)
			_, err := c.Do(context.Background(), request("GET"), true)
			var api *APIError
			if !errors.As(err, &api) || calls != 1 || len(*waits) != 0 || api.RetryAfter == "" {
				t.Fatal("overflowed or retried", err, calls, *waits)
			}
		})
	}
}

func TestConcurrentResponsesCannotShortenCooldown(t *testing.T) {
	for _, global := range []bool{false, true} {
		t.Run(fmt.Sprint(global), func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			defer once.Do(func() { close(release) })
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path == "/slow" {
					close(started)
					<-release
					w.Header().Set("X-Ratelimit-Remaining", "150")
					w.Header().Set("X-Esi-Error-Limit-Remain", "100")
				} else if global {
					w.Header().Set("X-Esi-Error-Limit-Remain", "0")
					w.Header().Set("X-Esi-Error-Limit-Reset", "2")
				} else {
					w.Header().Set("Retry-After", "2")
					w.WriteHeader(429)
				}
				io.WriteString(w, `[]`)
			})
			done := make(chan error, 1)
			go func() {
				_, err := c.Do(context.Background(), groupedRequest("GET", "/slow", "shared", ""), true)
				done <- err
			}()
			<-started
			c.Do(context.Background(), groupedRequest("POST", "/exhaust", "shared", ""), true)
			once.Do(func() { close(release) })
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			_, err := c.Do(ctx, groupedRequest("GET", "/after", "shared", ""), true)
			if !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 2 {
				t.Fatal("late response cleared cooldown or cancellation failed", err, calls.Load())
			}
		})
	}
}

func TestNetworkConcurrencyBoundAndQueueCancellation(t *testing.T) {
	var active, peak atomic.Int32
	started := make(chan struct{}, 20)
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		started <- struct{}{}
		<-release
		io.WriteString(w, `[]`)
	})
	done := make(chan error, 12)
	for range 12 {
		go func() { _, err := c.Do(context.Background(), request("GET"), true); done <- err }()
	}
	for range maxInFlight {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("network queue stalled")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := c.Do(ctx, request("GET"), true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("queued request ignored cancellation", err)
	}
	once.Do(func() { close(release) })
	for range 12 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if peak.Load() != maxInFlight {
		t.Fatal("network concurrency not bounded", peak.Load())
	}
}

func TestCooldownsDoNotOccupyNetworkSlots(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, `[]`)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiting := make(chan struct{}, maxInFlight)
	c.wait = func(ctx context.Context, _ time.Duration) error {
		waiting <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	done := make(chan error, maxInFlight)
	for i := range maxInFlight {
		r := groupedRequest("GET", "/test", fmt.Sprint(i), "")
		u, _ := url.Parse(r.URL)
		c.rate.observe(r, u, 429, http.Header{"Retry-After": {"2"}}, time.Now())
		go func() { _, err := c.Do(ctx, r, true); done <- err }()
	}
	for range maxInFlight {
		select {
		case <-waiting:
		case <-time.After(3 * time.Second):
			t.Fatal("cooldown waiters did not start")
		}
	}
	unblocked, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if _, err := c.Do(unblocked, groupedRequest("GET", "/other", "unblocked", ""), true); err != nil {
		t.Fatal("cooldowns starved unrelated traffic", err)
	}
	cancel()
	for range maxInFlight {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("blocked requests reached server", calls.Load())
	}
}

func TestRateMetadataNeverInPreview(t *testing.T) {
	r := groupedRequest("GET", "/status", "internal-group", "")
	r.RateIdentity = "internal-identity"
	b, err := json.Marshal(r)
	if err != nil || strings.Contains(string(b), "internal-") {
		t.Fatal("internal metadata leaked into request preview", string(b), err)
	}
}

func TestCooldownSurvivesGroupChangeAndTokenRotation(t *testing.T) {
	c := New(time.Second)
	now, _ := fakeRateClock(c)
	r := groupedRequest("GET", "/one", "spec-group", "fixture-old-token")
	r.RateIdentity = "fixture-app:12345678"
	u, _ := url.Parse(r.URL)
	c.rate.observe(r, u, 429, http.Header{"X-Ratelimit-Group": {"old-group"}, "Retry-After": {"120"}}, *now)
	// A response already in flight learns a new group after the pause started.
	c.rate.observe(r, u, 200, http.Header{"X-Ratelimit-Group": {"new-group"}, "X-Ratelimit-Remaining": {"150"}}, *now)
	r.Header.Set("Authorization", "Bearer fixture-rotated-token")
	if until, _ := c.rate.deadline(r, u); until.Sub(*now) != 120*time.Second {
		t.Fatal("group change or token rotation bypassed cooldown", until)
	}
	r.URL = "https://esi.evetech.net/two"
	u, _ = url.Parse(r.URL)
	if until, _ := c.rate.deadline(r, u); until.Sub(*now) != 120*time.Second {
		t.Fatal("spec group lost its cooldown", until)
	}
	r.RateIdentity = "fixture-app:23456789"
	if until, _ := c.rate.deadline(r, u); until.After(*now) {
		t.Fatal("unrelated verified identity blocked", until)
	}
}

func TestOtherIdentityCannotRemapAnActiveCooldown(t *testing.T) {
	c := New(time.Second)
	now, _ := fakeRateClock(c)
	r := groupedRequest("GET", "/one", "", "fixture-one")
	u, _ := url.Parse(r.URL)
	c.rate.observe(r, u, 429, http.Header{"X-Ratelimit-Group": {"old-group"}, "Retry-After": {"120"}}, *now)
	other := groupedRequest("GET", "/one", "", "fixture-two")
	c.rate.observe(other, u, 200, http.Header{"X-Ratelimit-Group": {"new-group"}}, *now)
	if until, _ := c.rate.deadline(r, u); until.Sub(*now) != 120*time.Second {
		t.Fatal("another identity remapped an active cooldown", until)
	}
}

func TestReadErrorsReleaseNetworkSlotsAndRetainCooldown(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Length", "100")
		if r.URL.Path == "/exhaust" {
			w.Header().Set("X-Esi-Error-Limit-Remain", "0")
			w.Header().Set("X-Esi-Error-Limit-Reset", "120")
		}
		io.WriteString(w, `[]`)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for range maxInFlight + 2 {
		_, err := c.Do(ctx, request("GET"), true)
		var transport *TransportError
		if !errors.As(err, &transport) {
			t.Fatal("read failure leaked a network slot", err)
		}
	}
	c.Do(ctx, groupedRequest("GET", "/exhaust", "", ""), true)
	_, err := c.Do(ctx, request("GET"), true)
	var limit *RateLimitError
	if !errors.As(err, &limit) || calls.Load() != maxInFlight+3 {
		t.Fatal("failed response body discarded rate headers", err, calls.Load())
	}
}

func TestLegacyResetRetriesAndExtendedWaitBudget(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 3 {
			w.Header().Set("Retry-After", "0")
			w.Header().Set("X-Esi-Error-Limit-Reset", "2")
			w.WriteHeader(420)
		}
		io.WriteString(w, `[]`)
	})
	now, waits := fakeRateClock(c)
	if _, err := c.Do(context.Background(), request("GET"), true); err != nil || calls != 3 || !reflect.DeepEqual(*waits, []time.Duration{2 * time.Second, 2 * time.Second}) {
		t.Fatal("legacy reset retry failed or waited twice", err, calls, *waits)
	}
	r := request("GET")
	u, _ := url.Parse(r.URL)
	c.rate.observe(r, u, 420, http.Header{"X-Esi-Error-Limit-Reset": {"20"}}, *now)
	c.wait = func(ctx context.Context, d time.Duration) error {
		*now = now.Add(d)
		// Another response extends the pause while this request is waiting.
		c.rate.observe(r, u, 420, http.Header{"X-Esi-Error-Limit-Reset": {"50"}}, *now)
		return nil
	}
	_, err := c.Do(context.Background(), r, true)
	var limit *RateLimitError
	if !errors.As(err, &limit) || calls != 3 || limit.RetryAfter != 50*time.Second {
		t.Fatal("extended cooldown exceeded the cumulative wait budget", err, calls)
	}
}
