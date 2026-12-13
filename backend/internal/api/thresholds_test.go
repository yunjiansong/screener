package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
	"stockscreener/internal/screen"
)

func thresholdRequest(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, "http://127.0.0.1:8090"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:55821"
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestThresholdsAPI(t *testing.T) {
	s := testServer(t)
	s.cfg = config.Default()
	s.cfg.SECUserAgent = "secret@example.com"
	s.cfg.Dislocation.MaxDrawdown = -0.3
	h := s.Handler()
	const path = "/api/admin/thresholds"
	call := func(method, path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, thresholdRequest(method, path, body))
		if w.Code != status || strings.Contains(w.Body.String(), "secret@") || strings.Contains(w.Body.String(), "dataDir") {
			t.Fatalf("unexpected response to %s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	var data thresholdSettings
	if err := json.Unmarshal([]byte(call("GET", path, "", 200)), &data); err != nil {
		t.Fatal(err)
	}
	if data.Values.Dislocation.MaxDrawdown != -.3 || data.Defaults.Dislocation.MaxDrawdown != -.2 || data.Revision != "0" {
		t.Fatalf("file override/default not distinguished: %+v", data)
	}
	id, err := s.st.StartRun(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	e := &screen.Evaluation{Company: model.Company{CIK: 101, Ticker: "TEST", Years: []model.Year{{End: "2025-12-31"}}}, Quality: &screen.Quality{}}
	if err := s.st.SaveEvaluations(id, []*screen.Evaluation{e}); err != nil {
		t.Fatal(err)
	}
	if err := s.st.FinishRun(id, nil, nil); err != nil {
		t.Fatal(err)
	}
	data.Values.Dislocation.MaxDrawdown = -.2
	data.Values.Convexity.TroughMultiple = 9.25
	raw, _ := json.Marshal(thresholdUpdate{Values: data.Values, Revision: data.Revision})
	for _, bad := range []string{
		"null", "{}", string(raw) + "{}",
		strings.Replace(string(raw), `"maxDrawdown":-0.2`, `"maxDrawdown":0.2`, 1),
		strings.Replace(string(raw), `"maxDrawdown":-0.2`, `"maxDrawdown":null`, 1),
		strings.Replace(string(raw), `"maxDrawdown":-0.2,`, "", 1),
		strings.Replace(string(raw), `"minYears":5`, `"minYears":2.5`, 1),
		strings.Replace(string(raw), `"minYears":5`, `"minYears":13`, 1),
		strings.Replace(string(raw), `"minScore":50`, `"minScore":101`, 1),
		strings.Replace(string(raw), `"minLatestFcf":0.5`, `"minLatestFcf":0.5,"excludeSectors":[]`, 1),
		strings.Replace(string(raw), `"troughMultiple":9.25`, `"troughMultiple":0`, 1),
		strings.Replace(string(raw), `"revision":"0"`, `"revision":"0","listen":""`, 1),
	} {
		call("PUT", path, bad, 400)
	}
	saved := call("PUT", path, string(raw), 200)
	if !strings.Contains(saved, `"revision":"1"`) || call("GET", path, "", 200) != saved {
		t.Fatalf("wrong readback %s", saved)
	}
	call("PUT", path, string(raw), 409)
	if got := call("GET", "/api/config", "", 200); !strings.Contains(got, `"maxDrawdown":-0.2`) {
		t.Fatal(got)
	}
	if got := call("GET", "/api/companies", "", 200); !strings.Contains(got, `"thresholdsChanged":true`) || !strings.Contains(got, `"maxDrawdown":-0.3`) {
		t.Fatal(got)
	}
	req := thresholdRequest("POST", "/api/companies/TEST/price", "")
	req.SetPathValue("ticker", "TEST")
	_, _, effective, ok := s.latestEvaluation(httptest.NewRecorder(), req)
	if !ok || effective.Thresholds() != data.Values || s.cfg.Dislocation.MaxDrawdown != -.3 {
		t.Fatal("manual refresh did not acquire independent settings")
	}
	w := httptest.NewRecorder()
	req = thresholdRequest("POST", "/api/runs", "")
	req.Header.Set("X-Threshold-Revision", "0")
	h.ServeHTTP(w, req)
	if w.Code != 409 {
		t.Fatalf("accepted stale run: %d", w.Code)
	}
}

func TestLocalThresholdsOnly(t *testing.T) {
	h := testServer(t).Handler()
	for _, tc := range []struct {
		peer, host, origin, content string
		code                        int
	}{
		{"203.0.113.1:123", "localhost:8090", "", "application/json", 403},
		{"127.0.0.1:123", "untrusted.invalid:8090", "", "application/json", 403},
		{"127.0.0.1:123", "127.0.0.1:8090", "https://untrusted.invalid", "application/json", 403},
		{"127.0.0.1:123", "127.0.0.1:8090", "", "text/plain", 415},
		{"[::1]:123", "[::1]:8090", "", "application/json", 400},
	} {
		req := thresholdRequest("PUT", "/api/admin/thresholds", "{}")
		req.Host, req.RemoteAddr = tc.host, tc.peer
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Content-Type", tc.content)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Errorf("%+v returned %d", tc, w.Code)
		}
	}
}
