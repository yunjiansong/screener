package trend

import (
	"math"
	"testing"
	"time"

	"stockscreener/internal/yahoo"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestSMAWindowAndWarmup(t *testing.T) {
	got := SMA([]float64{1, 2, 3, 4, 5}, 3)
	if got[0] != nil || got[1] != nil {
		t.Fatalf("first n-1 values must be nil, got %v %v", got[0], got[1])
	}
	for i, want := range map[int]float64{2: 2, 3: 3, 4: 4} {
		if got[i] == nil || !near(*got[i], want) {
			t.Fatalf("SMA[%d] = %v, want %v", i, got[i], want)
		}
	}
	// Never falls back to a shorter window.
	for _, v := range SMA([]float64{1, 2}, 3) {
		if v != nil {
			t.Fatal("fewer than n values must give no average")
		}
	}
	if v := SMA([]float64{1, 2}, 0); v[0] != nil || v[1] != nil {
		t.Fatal("n <= 0 gives no average")
	}
}

// Trading days (Mon–Fri) from start, n sessions, close = 1, 2, 3, ...
func sessions(start string, n int) []yahoo.Bar {
	d, _ := time.Parse(time.DateOnly, start)
	var out []yahoo.Bar
	for len(out) < n {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			out = append(out, yahoo.Bar{Date: d.Format(time.DateOnly), Close: float64(len(out) + 1)})
		}
		d = d.AddDate(0, 0, 1)
	}
	return out
}

func ny(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, newYork)
	if err != nil {
		panic(err)
	}
	return t
}

func TestInsufficientHistoryIsReported(t *testing.T) {
	bars := sessions("2026-01-05", 150) // last session 2026-07-31 (Fri)
	r := Build(&yahoo.Chart{Currency: "USD", Bars: bars}, ny("2026-08-04 10:00"))
	for _, c := range r.Daily.Compare {
		switch c.Period {
		case 200:
			if c.SMA != nil || c.Deviation != nil || c.Have != 150 {
				t.Fatalf("200-day with 150 bars must be empty, got %+v", c)
			}
		case 50:
			// mean of closes 101..150 = 125.5; latest close 150.
			if c.SMA == nil || !near(*c.SMA, 125.5) || !near(*c.Deviation, 150/125.5-1) || c.Date != bars[149].Date {
				t.Fatalf("50-day compare wrong: %+v", c)
			}
		}
	}
	if last := r.Daily.Points[len(r.Daily.Points)-1]; last.SMA[200] != nil {
		t.Fatal("chart point must not carry a 200-day SMA without 200 bars")
	}
}

func TestMissingAndDuplicateBarsAreSkipped(t *testing.T) {
	bars := []yahoo.Bar{{Date: "2026-03-02", Close: 10}, {Date: "2026-03-03", Close: 0}, {Date: "2026-03-04", Close: 20},
		{Date: "2026-03-04", Close: 30}, {Date: "2026-03-05", Close: 40}}
	r := Build(&yahoo.Chart{Bars: bars}, ny("2026-03-10 12:00"))
	if len(r.Daily.Points) != 3 {
		t.Fatalf("want 3 settled bars (zero dropped, duplicate replaced), got %+v", r.Daily.Points)
	}
	if got := r.Daily.Points[1].Close; got != 30 {
		t.Fatalf("duplicate date keeps the later bar, got %v", got)
	}
}

func TestIntradayBarIsDropped(t *testing.T) {
	bars := sessions("2026-01-05", 210) // last session 2026-10-23 (Fri)
	last := bars[len(bars)-1].Date
	open := Build(&yahoo.Chart{Bars: bars}, ny(last+" 11:00"))
	if open.Daily.Dropped != last || len(open.Daily.Points) != 209 {
		t.Fatalf("intraday bar must be dropped, got dropped=%q n=%d", open.Daily.Dropped, len(open.Daily.Points))
	}
	c := open.Daily.Compare[3]
	if c.Period != 200 || c.Date != bars[208].Date || c.Close != 209 {
		t.Fatalf("compare must use the last settled close: %+v", c)
	}
	closed := Build(&yahoo.Chart{Bars: bars}, ny(last+" 16:30"))
	if closed.Daily.Dropped != "" || len(closed.Daily.Points) != 210 {
		t.Fatal("after the close the bar is final")
	}
}

func TestWeeklyBoundaries(t *testing.T) {
	// Week of 2026-03-30: Good Friday 04-03 is a holiday, so Thursday closes the week.
	daily := []yahoo.Bar{
		{Date: "2026-03-26", Close: 1}, {Date: "2026-03-27", Close: 2}, // Thu, Fri
		{Date: "2026-03-30", Close: 3}, {Date: "2026-04-02", Close: 4}, // Mon, Thu (holiday Fri)
		{Date: "2026-04-06", Close: 5}, {Date: "2026-04-08", Close: 6}, // running week
	}
	w, dropped := Weekly(daily, ny("2026-04-10 17:00")) // Friday evening: the week is not over yet
	if dropped != "2026-04-06" || len(w) != 2 {
		t.Fatalf("running week must be excluded, got %v dropped=%q", w, dropped)
	}
	if w[0] != (yahoo.Bar{Date: "2026-03-27", Close: 2}) || w[1] != (yahoo.Bar{Date: "2026-04-02", Close: 4}) {
		t.Fatalf("week close = last trading day's close on its own date, got %v", w)
	}
	w, dropped = Weekly(daily, ny("2026-04-11 00:00")) // Saturday: week complete
	if dropped != "" || len(w) != 3 || w[2].Date != "2026-04-08" || w[2].Close != 6 {
		t.Fatalf("finished week must be included, got %v dropped=%q", w, dropped)
	}
	// Sunday dates belong to the week that started the previous Monday.
	if weekStart("2026-04-12") != "2026-04-06" || weekStart("2026-04-13") != "2026-04-13" {
		t.Fatal("weeks run Monday–Sunday")
	}
}

func TestWeeklySMAUsesCompletedWeeks(t *testing.T) {
	bars := sessions("2025-11-03", 230) // Mon start, 46 full weeks; last bar Fri 2026-09-18
	r := Build(&yahoo.Chart{Bars: bars}, ny("2026-09-19 09:00"))
	if len(r.Weekly.Points) != 46 || r.Weekly.Dropped != "" {
		t.Fatalf("want 46 completed weeks, got %d (dropped %q)", len(r.Weekly.Points), r.Weekly.Dropped)
	}
	c := r.Weekly.Compare[2] // 40 weeks: Friday closes are 5k for k=7..46 → mean 5*26.5
	if c.Period != 40 || c.SMA == nil || !near(*c.SMA, 132.5) || c.Close != 230 {
		t.Fatalf("40-week SMA wrong: %+v", c)
	}
	// Same data on the Friday afternoon: the current week drops out, leaving 45 weeks.
	r = Build(&yahoo.Chart{Bars: bars}, ny("2026-09-18 17:00"))
	if len(r.Weekly.Points) != 45 || r.Weekly.Dropped != "2026-09-14" {
		t.Fatalf("running week must drop, got %d %q", len(r.Weekly.Points), r.Weekly.Dropped)
	}
}
