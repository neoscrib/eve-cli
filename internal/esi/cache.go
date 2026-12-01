package esi

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxCacheAge = time.Duration(1<<31) * time.Second

type cacheEntry struct {
	Response Response
	Expires  time.Time
	Stored   time.Time
	Age      time.Duration
	revision uint64
}

func (c *Client) now() time.Time {
	if c.clock != nil {
		return c.clock()
	}
	return time.Now()
}

func cacheKey(r Request, u *url.URL) string {
	normalized := *u
	if query, err := url.ParseQuery(u.RawQuery); err == nil {
		normalized.RawQuery = query.Encode() // Keep the order of repeated values.
	}
	headers := r.Header.Clone()
	// Cache directives affect reuse, not the selected representation. All other
	// request headers partition entries, including compatibility date/language.
	headers.Del("Cache-Control")
	headers.Del("Pragma")
	var representation bytes.Buffer
	headers.Write(&representation)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(r.Method+" "+normalized.String()+" "+representation.String())))
}

func canCacheRequest(r Request, bypass bool, controls map[string][]string) bool {
	if bypass || r.Method != "GET" || len(r.Body) != 0 || controls["no-store"] != nil {
		return false
	}
	for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Range", "If-Range", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since"} {
		if r.Header.Get(name) != "" {
			return false
		}
	}
	return true
}

// cacheControls respects quoted commas, repeated header lines, and directive
// name casing. Unknown extensions cannot manufacture recognized directives.
func cacheControls(header http.Header) map[string][]string {
	result := map[string][]string{}
	for _, line := range header.Values("Cache-Control") {
		start, quoted, escaped := 0, false, false
		for i := 0; i <= len(line); i++ {
			if i == len(line) || line[i] == ',' && !quoted {
				name, value, _ := strings.Cut(strings.TrimSpace(line[start:i]), "=")
				name = strings.ToLower(strings.TrimSpace(name))
				if name != "" {
					result[name] = append(result[name], strings.TrimSpace(value))
				}
				start = i + 1
				continue
			}
			if escaped {
				escaped = false
			} else if quoted && line[i] == '\\' {
				escaped = true
			} else if line[i] == '"' {
				quoted = !quoted
			}
		}
	}
	return result
}

func deltaSeconds(values []string) (time.Duration, bool) {
	if len(values) != 1 {
		return 0, false
	}
	value := strings.TrimSpace(values[0])
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		value = value[1 : len(value)-1]
	}
	if value == "" {
		return 0, false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return 0, false
		}
	}
	seconds, err := strconv.ParseUint(value, 10, 64)
	if err != nil || seconds > 1<<31 {
		return maxCacheAge, true // RFC 9111 section 1.2.2 overflow handling.
	}
	return time.Duration(seconds) * time.Second, true
}

func boundedAge(age, elapsed time.Duration) time.Duration {
	elapsed = max(0, elapsed)
	if age >= maxCacheAge || elapsed >= maxCacheAge-age {
		return maxCacheAge
	}
	return age + elapsed
}

func newCacheEntry(response Response, sent, received time.Time) (cacheEntry, bool) {
	entry := cacheEntry{Response: cloneResponse(response), Stored: received}
	headers := response.Header
	controls := cacheControls(headers)
	store := response.Status == http.StatusOK && controls["no-store"] == nil && controls["private"] == nil && headers.Get("Set-Cookie") == "" && headers.Get("Content-Range") == ""
	for _, line := range headers.Values("Vary") {
		for _, field := range strings.Split(line, ",") {
			field = strings.TrimSpace(field)
			if field == "*" || strings.EqualFold(field, "Cache-Control") || strings.EqualFold(field, "Pragma") {
				store = false
			}
		}
	}
	date, err := http.ParseTime(headers.Get("Date"))
	if err != nil {
		date = received
	}
	age := time.Duration(0)
	validAge := true
	if values := headers.Values("Age"); len(values) > 0 {
		age, validAge = deltaSeconds(values)
		if len(values) == 1 && strings.HasPrefix(strings.TrimSpace(values[0]), `"`) {
			validAge = false // Age uses digits, unlike quoted Cache-Control values.
		}
	}
	entry.Age = max(max(0, received.Sub(date)), boundedAge(age, received.Sub(sent)))
	lifetime := time.Duration(0)
	if values, exists := controls["max-age"]; exists {
		lifetime, _ = deltaSeconds(values) // Duplicates/malformed values stay stale.
	} else if expires, err := http.ParseTime(headers.Get("Expires")); err == nil {
		lifetime = min(maxCacheAge, max(0, expires.Sub(date)))
	}
	if controls["no-cache"] != nil || !validAge {
		lifetime = 0
	}
	entry.Expires = received.Add(max(0, lifetime-entry.Age))
	return entry, store
}

func (e cacheEntry) fresh(now time.Time, header http.Header, controls map[string][]string) bool {
	if !now.Before(e.Expires) || controls["no-cache"] != nil {
		return false
	}
	if len(header.Values("Cache-Control")) == 0 && strings.EqualFold(strings.TrimSpace(header.Get("Pragma")), "no-cache") {
		return false
	}
	if values, present := controls["max-age"]; present {
		limit, valid := deltaSeconds(values)
		if !valid || limit == 0 || boundedAge(e.Age, now.Sub(e.Stored)) >= limit {
			return false
		}
	}
	if values, present := controls["min-fresh"]; present {
		limit, valid := deltaSeconds(values)
		if !valid || e.Expires.Sub(now) <= limit {
			return false
		}
	}
	return true
}

func (e cacheEntry) response(now time.Time) Response {
	response := cloneResponse(e.Response)
	response.Header.Set("Age", strconv.FormatInt(int64(boundedAge(e.Age, now.Sub(e.Stored))/time.Second), 10))
	return response
}

func revalidatedResponse(cached, validation Response) (Response, error) {
	if tag := validation.Header.Get("ETag"); tag != "" {
		old := cached.Header.Get("ETag")
		weakMatch := strings.HasPrefix(tag, "W/") && strings.TrimPrefix(tag, "W/") == strings.TrimPrefix(old, "W/")
		if tag != old && !weakMatch {
			return Response{}, fmt.Errorf("304 validator does not match cached representation")
		}
	} else if cached.Header.Get("ETag") == "" && validation.Header.Get("Last-Modified") != "" {
		old, oldErr := http.ParseTime(cached.Header.Get("Last-Modified"))
		modified, err := http.ParseTime(validation.Header.Get("Last-Modified"))
		if oldErr != nil || err != nil || !old.Equal(modified) {
			return Response{}, fmt.Errorf("304 validator does not match cached representation")
		}
	}
	result := cloneResponse(cached)
	// The age and date describe this validation, not the earlier response.
	result.Header.Del("Age")
	result.Header.Del("Date")
	for name, values := range validation.Header {
		if name == "Content-Length" {
			continue // A bodyless response cannot change the cached body's length.
		}
		result.Header[name] = append([]string(nil), values...)
	}
	return result, nil
}

func (c *Client) saveCache(key string, entry cacheEntry, store bool, expected uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if expected != 0 && c.cache[key].revision != expected {
		return // A delayed validation must not replace a concurrent newer entry.
	}
	if !store {
		delete(c.cache, key)
		return
	}
	if c.cache == nil {
		c.cache = map[string]cacheEntry{}
	}
	c.revision++
	entry.revision = c.revision
	c.cache[key] = entry
}
