package esi

import (
	"context"
	"crypto/sha256"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxRateWait = 60 * time.Second
	maxInFlight = 4
)

type rateKey struct {
	group string
	// Tokens are never retained in the limiter or decoded as unverified JWTs.
	identity [sha256.Size]byte
}

type rateControl struct {
	mu     sync.Mutex
	slots  chan struct{}
	global time.Time
	groups map[rateKey]time.Time
	routes map[rateKey]string
}

func routeKey(r Request, u *url.URL) string { return r.Method + " " + u.EscapedPath() }

// Call with the rate-control lock held. Official spec groups are available even
// before a route's first response. Headers can teach us groups for other routes.
func (l *rateControl) key(r Request, u *url.URL) rateKey {
	identity := "credential:" + strings.Join(r.Header.Values("Authorization"), "\x00")
	if r.RateIdentity != "" && r.Header.Get("Authorization") != "" {
		identity = "verified:" + r.RateIdentity
	}
	digest := sha256.Sum256([]byte(identity))
	route := routeKey(r, u)
	group := l.routes[rateKey{route, digest}]
	if group == "" {
		group = r.RateGroup
	}
	if group != "" {
		group = "group:" + group
	} else {
		// Ignore query values so pages share a cooldown. Do not guess which
		// unrelated routes share a bucket when the spec/headers do not say.
		group = "route:" + route
	}
	return rateKey{group, digest}
}

func (l *rateControl) deadline(r Request, u *url.URL) (time.Time, chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.slots == nil {
		l.slots = make(chan struct{}, maxInFlight)
	}
	until := l.global
	key := l.key(r, u)
	if group := l.groups[key]; group.After(until) {
		until = group
	}
	if r.RateGroup != "" {
		if group := l.groups[rateKey{"group:" + r.RateGroup, key.identity}]; group.After(until) {
			until = group
		}
	}
	return until, l.slots
}

// acquire bounds all network attempts, including retries. Cooldowns do not hold
// slots, so a blocked group cannot starve unrelated traffic. A second check after
// acquiring a slot sees headers from requests that finished while we queued.
func (c *Client) acquire(ctx context.Context, r Request, u *url.URL) (func(), error) {
	budget := c.now().Add(maxRateWait)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		until, slots := c.rate.deadline(r, u)
		now := c.now()
		if until.After(now) {
			if until.After(budget) {
				return nil, &RateLimitError{RetryAfter: until.Sub(now)}
			}
			if err := c.pause(ctx, until.Sub(now)); err != nil {
				return nil, err
			}
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case slots <- struct{}{}:
		}
		until, _ = c.rate.deadline(r, u)
		if ctx.Err() != nil || until.After(c.now()) {
			<-slots
			continue
		}
		return func() { <-slots }, nil
	}
}

func (l *rateControl) observe(r Request, u *url.URL, status int, h http.Header, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.groups == nil {
		l.groups = make(map[rateKey]time.Time)
		l.routes = make(map[rateKey]string)
	}
	for key, until := range l.groups {
		if !until.After(now) {
			delete(l.groups, key)
		}
	}
	before := l.key(r, u)
	if group, ok := singleHeader(h, "X-Ratelimit-Group"); ok && validGroup(group) {
		l.routes[rateKey{routeKey(r, u), before.identity}] = group
	}
	key := l.key(r, u)
	keys := []rateKey{before, key}
	if r.RateGroup != "" {
		keys = append(keys, rateKey{"group:" + r.RateGroup, key.identity})
	}
	// Learning or changing a route group must not bypass an existing pause.
	var existing time.Time
	for _, k := range keys {
		if l.groups[k].After(existing) {
			existing = l.groups[k]
		}
	}
	for _, k := range keys {
		if existing.After(now) {
			l.groups[k] = existing
		}
	}
	// Never shorten an active deadline: another response may have been in
	// flight before the exhaustion response, or concern a different bucket.
	blockGroup := func(delay time.Duration) {
		until := now.Add(delay)
		for _, k := range keys {
			if until.After(l.groups[k]) {
				l.groups[k] = until
			}
		}
	}
	blockGlobal := func(delay time.Duration) {
		if until := now.Add(delay); until.After(l.global) {
			l.global = until
		}
	}
	if remain, ok := headerSeconds(h, "X-ESI-Error-Limit-Remain"); ok && remain == 0 {
		if reset, ok := headerSeconds(h, "X-ESI-Error-Limit-Reset"); ok {
			blockGlobal(reset)
		}
	}
	if status == 420 {
		if delay, ok := retryDelay(status, h, now); ok {
			blockGlobal(delay)
		}
	}
	if status == http.StatusTooManyRequests {
		if delay, ok := retryDelay(status, h, now); ok {
			blockGroup(delay)
			return // Retry-After is more precise than the floating-window size.
		}
	}
	if remaining, ok := headerSeconds(h, "X-Ratelimit-Remaining"); ok && remaining == 0 {
		if window, ok := rateWindow(h); ok {
			// There is no reset timestamp on successful bucket responses.
			// A full window is conservative; inventing an earlier reset is not.
			blockGroup(window)
		}
	}
}

func validGroup(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, ch := range s {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.ContainsRune("-_.", ch)) {
			return false
		}
	}
	return true
}

func singleHeader(h http.Header, name string) (string, bool) {
	values := h.Values(name)
	if len(values) != 1 {
		return "", false
	}
	value := strings.TrimSpace(values[0])
	return value, value != ""
}

// Decimal seconds saturate before multiplying, including numbers too large for
// uint64. Malformed/signed/duplicate values never turn into negative waits.
func seconds(s string) (time.Duration, bool) {
	if s == "" {
		return 0, false
	}
	const max = uint64(math.MaxInt64 / int64(time.Second))
	var n uint64
	for _, digit := range s {
		if digit < '0' || digit > '9' {
			return 0, false
		}
		if n > max/10 || n*10+uint64(digit-'0') > max {
			n = max
		} else {
			n = n*10 + uint64(digit-'0')
		}
	}
	return time.Duration(n) * time.Second, true
}

func headerSeconds(h http.Header, name string) (time.Duration, bool) {
	value, ok := singleHeader(h, name)
	if !ok {
		return 0, false
	}
	return seconds(value)
}

func retryDelay(status int, h http.Header, now time.Time) (time.Duration, bool) {
	var delay time.Duration
	var valid bool
	if value, ok := singleHeader(h, "Retry-After"); ok {
		delay, valid = seconds(value)
		if !valid {
			if date, err := http.ParseTime(value); err == nil {
				delay, valid = max(0, date.Sub(now)), true
			}
		}
	}
	if status == 420 {
		if reset, ok := headerSeconds(h, "X-ESI-Error-Limit-Reset"); ok {
			delay, valid = max(delay, reset), true
		}
	}
	return delay, valid
}

func rateWindow(h http.Header) (time.Duration, bool) {
	value, ok := singleHeader(h, "X-Ratelimit-Limit")
	if !ok {
		return 0, false
	}
	tokens, window, ok := strings.Cut(value, "/")
	if n, err := strconv.ParseUint(tokens, 10, 63); !ok || err != nil || n == 0 || len(window) < 2 {
		return 0, false
	}
	unit := window[len(window)-1]
	if unit != 'm' && unit != 'h' {
		return 0, false
	}
	if _, ok := seconds(window[:len(window)-1]); !ok {
		return 0, false
	}
	d, err := time.ParseDuration(window)
	return d, err == nil && d > 0
}

func roundedDelay(delay time.Duration) string {
	// Ceiling without duration overflow.
	seconds := int64(delay / time.Second)
	if delay%time.Second > 0 {
		seconds++
	}
	return strconv.FormatInt(seconds, 10) + "s"
}

func (c *Client) pause(ctx context.Context, delay time.Duration) error {
	if c.wait != nil {
		return c.wait(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
