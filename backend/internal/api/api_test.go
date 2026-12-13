package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"stockscreener/internal/alerts"
	"stockscreener/internal/model"
	"stockscreener/internal/screen"
	"stockscreener/internal/store"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "screener.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Server{st: st}
}

func TestValueParamsRejectInvalidWrites(t *testing.T) {
	s := testServer(t)
	handler := s.Handler()
	put := func(body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/value-params/default", strings.NewReader(body))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("PUT %s returned %d, want %d", body, w.Code, want)
		}
	}
	valid := `{"discount":0.12,"fcfBase":"latest","off":["dcf","ai:grok"],"own":null,"years":30}`
	put(valid, http.StatusNoContent)
	for _, body := range []string{`{"discount":0}`, `{"years":100000000000}`, `{"years":1.5}`, `{"growth":"3"}`, `{"discount":0.04,"terminal":0.04}`, `{"off":[12]}`, `{"fcfBase":[]}`, `{"own":-2}`, `{"mos":0.1} {}`, `{"unknown":1}`} {
		put(body, http.StatusBadRequest)
	}
	got, err := s.st.ValueParams(0)
	if err != nil || string(got) != valid {
		t.Fatalf("saved parameters %s, err %v", got, err)
	}
	put("null", http.StatusNoContent)
	if raw, err := s.st.ValueParams(0); err != nil || len(raw) != 0 {
		t.Fatalf("clearing parameters left %q, err %v", raw, err)
	}
}

func TestJudgementMetricsSelectConsistentPrice(t *testing.T) {
	s := testServer(t)
	e := screen.Evaluation{
		Company:   model.Company{CIK: 101, Years: []model.Year{{End: "2025-12-31"}}},
		Quote:     &screen.MarketQuote{Price: 100, Date: "2026-05-12"},
		Valuation: &screen.Valuation{Price: 50, FCFYield: model.F(.1)},
	}
	if err := s.st.AddWatch(e.CIK, "TEST", "Example", 2, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		asOf         string
		price, yield float64
	}{{"2026-05-11", 100, .05}, {"", 100, .05}, {"2026-05-12", 125, .04}, {"2026-05-13", 125, .04}} {
		if err := s.st.SetSnapshot(e.CIK, alerts.Snapshot{Price: 125, AsOf: tc.asOf}); err != nil {
			t.Fatal(err)
		}
		metrics := s.judgementMetrics(&e)
		if metrics["price"] != tc.price || metrics["fcfYield"] != tc.yield {
			t.Errorf("asOf %s: metrics %v", tc.asOf, metrics)
		}
	}
	e.Quote = nil
	e.Valuation.Series = []screen.Point{{Date: "2026-06-01", Price: 50}}
	if got := s.judgementMetrics(&e)["price"]; got != 50 {
		t.Errorf("older watch price replaced the valuation month in a legacy evaluation: %v", got)
	}
}

func TestPromoteValueParamsThroughAPI(t *testing.T) {
	s := testServer(t)
	id, err := s.st.StartRun(nil)
	if err != nil {
		t.Fatal(err)
	}
	e := &screen.Evaluation{Company: model.Company{CIK: 101, Ticker: "TEST", Years: []model.Year{{End: "2025-12-31"}}}, Quality: &screen.Quality{}}
	if err := s.st.SaveEvaluations(id, []*screen.Evaluation{e}); err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	request := func(body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/companies/TEST/value-params/default", strings.NewReader(body))
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("PUT returned %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	request(`{"default":{"discount":0.1},"company":{"own":12}}`, http.StatusNoContent)
	request(`{"default":{"discount":0.2},"company":{"own":-5}}`, http.StatusBadRequest)
	request(`{"default":{"discount":0.2}}`, http.StatusBadRequest)
	for cik, want := range map[int]string{0: `{"discount":0.1}`, 101: `{"own":12}`} {
		got, err := s.st.ValueParams(cik)
		if err != nil || string(got) != want {
			t.Fatalf("cik %d stored %s, want %s, err %v", cik, got, want, err)
		}
	}
	request(`{"default":{"mos":0.3},"company":null}`, http.StatusNoContent)
	if got, err := s.st.ValueParams(101); err != nil || len(got) != 0 {
		t.Fatalf("company override not cleared: %s, %v", got, err)
	}
}
