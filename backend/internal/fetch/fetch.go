// Package fetch is a rate-limited HTTP client with an atomic on-disk cache and in-flight request deduplication.
package fetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

var (
	ErrNotFound    = errors.New("not found")
	ErrRateLimited = errors.New("429 Too Many Requests")
)

type inflightCall struct {
	done chan struct{}
	body []byte
	err  error
}

type sharedState struct {
	interval time.Duration

	rateMu   sync.Mutex
	nextSlot time.Time
	cooldown map[string]time.Time

	flightMu sync.Mutex
	inflight map[string]*inflightCall
}

type Client struct {
	hc          *http.Client
	ua          string
	cacheDir    string
	maxAttempts int
	state       *sharedState
}

// New creates an HTTP client paced to requestsPerSecond without leaking background tickers.
func New(userAgent, cacheDir string, requestsPerSecond float64) *Client {
	var interval time.Duration
	if requestsPerSecond > 0 {
		interval = time.Duration(float64(time.Second) / requestsPerSecond)
	}
	return &Client{
		hc:          &http.Client{Timeout: 60 * time.Second},
		ua:          userAgent,
		cacheDir:    cacheDir,
		maxAttempts: 4,
		state: &sharedState{
			interval: interval,
			cooldown: make(map[string]time.Time),
			inflight: map[string]*inflightCall{},
		},
	}
}

// MaxAttempts overrides the retry count on transient 429/5xx/network errors (minimum 1).
func (c *Client) MaxAttempts(n int) *Client {
	if n < 1 {
		n = 1
	}
	c.maxAttempts = n
	return c
}

// WithMaxAttempts returns a view sharing the same rate limiter, HTTP transport and in-flight
// deduplication, with a different retry count for interactive calls.
func (c *Client) WithMaxAttempts(n int) *Client {
	if n < 1 {
		n = 1
	}
	return &Client{
		hc:          c.hc,
		ua:          c.ua,
		cacheDir:    c.cacheDir,
		maxAttempts: n,
		state:       c.state,
	}
}

// GetCached returns the cached body for key regardless of age, if present on disk.
func (c *Client) GetCached(key string) ([]byte, error) {
	return os.ReadFile(filepath.Join(c.cacheDir, key))
}

// HTTP1 forces HTTP/1.1. Some unofficial endpoints (Google translate) answer Go's
// HTTP/2 client with 429 while accepting the same request over HTTP/1.1.
func (c *Client) HTTP1() *Client {
	c.hc = &http.Client{Timeout: c.hc.Timeout, Transport: &http.Transport{
		Proxy:        http.ProxyFromEnvironment,
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
	}}
	return c
}

// Get returns the body for url, served from cache/<key> when younger than maxAge.
// 404 responses are cached too, so missing resources are not re-requested every run.
func (c *Client) Get(ctx context.Context, url, key string, maxAge time.Duration) ([]byte, error) {
	return c.GetWith(ctx, url, key, maxAge, nil)
}

// GetWith is Get with extra request headers (e.g. Accept for unofficial JSON APIs).
// Concurrent cache misses for the same key share one upstream request.
func (c *Client) GetWith(ctx context.Context, url, key string, maxAge time.Duration, extra http.Header) ([]byte, error) {
	return c.get(ctx, url, key, maxAge, extra, nil)
}

// GetValidated only writes successful responses accepted by validate. A fresh
// cache entry written before validation was introduced must also pass the check.
func (c *Client) GetValidated(ctx context.Context, url, key string, maxAge time.Duration, validate func([]byte) error) ([]byte, error) {
	return c.get(ctx, url, key, maxAge, nil, validate)
}

func (c *Client) get(ctx context.Context, url, key string, maxAge time.Duration, extra http.Header, validate func([]byte) error) ([]byte, error) {
	path := filepath.Join(c.cacheDir, key)
	if fresh(path, maxAge) {
		body, err := os.ReadFile(path)
		if err != nil || validate == nil || validate(body) == nil {
			return body, err
		}
	}
	if fresh(path+".404", maxAge) {
		return nil, ErrNotFound
	}

	st := c.state
	st.flightMu.Lock()
	if call, ok := st.inflight[key]; ok {
		st.flightMu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return append([]byte(nil), call.body...), nil
		}
	}
	call := &inflightCall{done: make(chan struct{})}
	st.inflight[key] = call
	st.flightMu.Unlock()

	body, err := c.fetchAndCache(ctx, url, path, extra, validate)
	call.body, call.err = body, err
	close(call.done)

	st.flightMu.Lock()
	delete(st.inflight, key)
	st.flightMu.Unlock()

	if err != nil {
		return nil, err
	}
	return append([]byte(nil), body...), nil
}

func (c *Client) fetchAndCache(ctx context.Context, url, path string, extra http.Header, validate func([]byte) error) ([]byte, error) {
	var lastErr error
	attempts := c.maxAttempts
	if attempts < 1 {
		attempts = 1
	}
	for attempt := range attempts {
		if attempt > 0 {
			if err := sleep(ctx, time.Duration(1<<attempt)*time.Second); err != nil {
				return nil, err
			}
		}
		resp, err := c.do(ctx, url, extra)
		if err != nil {
			if errors.Is(err, ErrRateLimited) || ctx.Err() != nil {
				return nil, err
			}
			lastErr = err
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		switch {
		case err != nil:
			lastErr = err
		case resp.StatusCode == http.StatusOK:
			if validate != nil {
				if err := validate(body); err != nil {
					return nil, err
				}
			}
			return body, writeAtomic(path, body)
		case resp.StatusCode == http.StatusNotFound:
			_ = writeAtomic(path+".404", nil)
			return nil, ErrNotFound
		case resp.StatusCode == http.StatusTooManyRequests:
			return nil, fmt.Errorf("GET %s: %w", url, ErrRateLimited)
		case resp.StatusCode >= 500:
			lastErr = fmt.Errorf("GET %s: %s", url, resp.Status)
		default:
			return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
		}
	}
	return nil, lastErr
}

// Download streams url to cache/<key> unless a copy younger than maxAge exists, returning the path.
func (c *Client) Download(ctx context.Context, url, key string, maxAge time.Duration) (string, error) {
	path := filepath.Join(c.cacheDir, key)
	if fresh(path, maxAge) {
		return path, nil
	}
	resp, err := c.do(ctx, url, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.part")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return path, nil
}

func (c *Client) waitTurn(ctx context.Context) error {
	st := c.state
	if st == nil || st.interval <= 0 {
		return ctx.Err()
	}
	st.rateMu.Lock()
	now := time.Now()
	slot := now
	if st.nextSlot.After(now) {
		slot = st.nextSlot
	}
	st.nextSlot = slot.Add(st.interval)
	wait := slot.Sub(now)
	st.rateMu.Unlock()
	if wait <= 0 {
		return ctx.Err()
	}
	return sleep(ctx, wait)
}

func (c *Client) do(ctx context.Context, url string, extra http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	host := req.URL.Host
	if c.coolingDown(host) {
		return nil, fmt.Errorf("GET %s: %w", host, ErrRateLimited)
	}
	if err := c.waitTurn(ctx); err != nil {
		return nil, err
	}
	if c.coolingDown(host) {
		return nil, fmt.Errorf("GET %s: %w", host, ErrRateLimited)
	}
	req.Header.Set("User-Agent", c.ua)
	for k, vs := range extra {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	// A download-only client has no timeout; large archives take minutes.
	hc := c.hc
	if filepath.Ext(url) == ".zip" {
		hc = &http.Client{}
	}
	resp, err := hc.Do(req)
	if err == nil && resp.StatusCode == http.StatusTooManyRequests {
		now := time.Now()
		until := now.Add(time.Minute)
		retry := resp.Header.Get("Retry-After")
		if seconds, err := strconv.ParseUint(retry, 10, 32); err == nil && seconds > 0 {
			until = now.Add(time.Duration(seconds) * time.Second)
		} else if date, err := http.ParseTime(retry); err == nil && date.After(now) {
			until = date
		}
		c.state.rateMu.Lock()
		if until.After(c.state.cooldown[host]) {
			c.state.cooldown[host] = until
		}
		c.state.rateMu.Unlock()
	}
	return resp, err
}

// A bulk run must stop contacting a rate-limited origin across symbols and
// workers, while cached data and other origins remain available.
func (c *Client) coolingDown(host string) bool {
	c.state.rateMu.Lock()
	defer c.state.rateMu.Unlock()
	return c.state.cooldown[host].After(time.Now())
}

// CacheDir is the on-disk cache root this client writes to.
func (c *Client) CacheDir() string { return c.cacheDir }

func fresh(path string, maxAge time.Duration) bool {
	st, err := os.Stat(path)
	return err == nil && time.Since(st.ModTime()) < maxAge
}

// writeAtomic writes to a temp file in the same directory and renames it into place so
// concurrent readers never observe a partially written cache file.
func writeAtomic(path string, body []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
