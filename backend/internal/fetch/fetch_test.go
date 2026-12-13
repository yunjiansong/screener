package fetch

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"stockscreener/internal/testhttp"
)

func TestSingleflightDeduplication(t *testing.T) {
	var hits atomic.Int32
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(60 * time.Millisecond)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	c := New("test-agent", t.TempDir(), 100)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			body, err := c.Get(context.Background(), "https://test.invalid/item", "item.json", time.Minute)
			if err != nil {
				errs <- err
				return
			}
			if string(body) != `{"ok":true}` {
				errs <- context.Canceled
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("upstream hits = %d, want 1", got)
	}
}

func TestRateLimiterSharesStateAcrossViews(t *testing.T) {
	c := New("test-agent", t.TempDir(), 50) // 20ms interval
	fast := c.WithMaxAttempts(1)
	start := time.Now()
	if err := c.waitTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := fast.waitTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 15*time.Millisecond {
		t.Fatalf("elapsed = %v, expected shared pacing >= 15ms", elapsed)
	}
}

func TestWaitTurnHonorsContextCancel(t *testing.T) {
	c := New("test-agent", t.TempDir(), 0.2) // 5s interval
	if err := c.waitTurn(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := c.waitTurn(ctx); err == nil {
		t.Fatal("expected context deadline error")
	}
}

func TestRateLimitedHostBacksOffAcrossSymbols(t *testing.T) {
	var requests atomic.Int32
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Host == "data.test" {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte("ok"))
	})
	c := New("test-agent", t.TempDir(), 0)
	for _, key := range []string{"one", "two"} {
		_, err := c.WithMaxAttempts(2).Get(context.Background(), "https://data.test/"+key, key, time.Minute)
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("expected rate limit, got %v", err)
		}
	}
	if time.Until(c.state.cooldown["data.test"]) < 119*time.Second {
		t.Fatal("server requested backoff was shortened")
	}
	if _, err := c.Get(context.Background(), "https://other.test/three", "three", time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("got %d requests, want one per host", got)
	}
}
