// Package testhttp routes requests to in-memory handlers for offline tests.
package testhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type handlerTransport struct{ http.Handler }

func (h handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	resp := rec.Result()
	resp.Request = r
	return resp, nil
}

// Serve replaces the default transport for a non-parallel test only.
func Serve(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = handlerTransport{handler}
	t.Cleanup(func() { http.DefaultTransport = old })
}
