package calendar

import (
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"stockscreener/internal/fetch"
	"stockscreener/internal/testhttp"
)

func calendarFixture(t *testing.T, reportDate, secRecent string) *Service {
	t.Helper()
	testhttp.Serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Host {
		case "api.nasdaq.com":
			fmt.Fprintf(w, `{"data":{"reportText":%q}}`, reportDate)
		case "data.sec.gov":
			io.WriteString(w, `{"filings":{"recent":`+secRecent+`}}`)
		default:
			t.Errorf("unexpected request to %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	client := fetch.New("test", t.TempDir(), 0).MaxAttempts(1)
	return New(client, client)
}

func TestNextDiscardsPastNasdaqDates(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	for _, reportDate := range []string{"12/10/2026", "11/15/2026"} {
		t.Run(reportDate, func(t *testing.T) {
			s := calendarFixture(t, reportDate, `{}`)
			if e := s.nextAt(t.Context(), 123, "ABC", now); e != nil {
				t.Fatalf("past report with no fallback returned %+v", e)
			}
		})
	}
}

func TestNextAdvancesAtNewYorkMidnight(t *testing.T) {
	s := calendarFixture(t, "12/10/2026", `{"form":["8-K","8-K"],"items":["2.02","2.02"],"filingDate":["2026-09-12"]}`)
	// The first instant is December 10 in New York, despite the UTC date.
	before := time.Date(2026, 12, 11, 4, 59, 0, 0, time.UTC)
	if e := s.nextAt(t.Context(), 123, "ABC", before); e == nil || e.Date != "2026-12-10" || e.Source != "nasdaq" {
		t.Fatalf("report today returned %+v", e)
	}
	// Reuse the service to exercise the six-hour memo. The second SEC row has no filing date.
	if e := s.nextAt(t.Context(), 123, "ABC", before.Add(time.Minute)); e == nil || e.Date != "2026-12-12" || e.Source != "sec" || !e.Estimated {
		t.Fatalf("next day returned %+v", e)
	}
}
