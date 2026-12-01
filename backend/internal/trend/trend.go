// Package trend computes simple moving averages (SMA) of closing prices on daily and weekly
// bars, and compares the latest close with each average. It only describes where the price
// sits relative to its average; it does not feed the screen or produce trade signals.
package trend

import (
	"time"

	"stockscreener/internal/yahoo"
)

// Common periods. Daily periods are trading sessions; weekly periods are completed weeks.
// 40 weeks is a common weekly counterpart of the 200-day average but not equal to it.
var (
	DailyPeriods  = []int{20, 50, 100, 200}
	WeeklyPeriods = []int{10, 20, 40}
)

// Point is one bar with its moving averages (nil = not enough history yet).
type Point struct {
	Date  string           `json:"date"`
	Close float64          `json:"close"`
	SMA   map[int]*float64 `json:"sma"`
}

// Compare is the latest close against one SMA, both taken at the same bar (same date and price basis).
type Compare struct {
	Period    int      `json:"period"`
	Have      int      `json:"have"` // bars available
	Date      string   `json:"date,omitempty"`
	Close     float64  `json:"close,omitempty"`
	SMA       *float64 `json:"sma"`       // nil when Have < Period
	Deviation *float64 `json:"deviation"` // close / SMA - 1
}

type Series struct {
	Unit    string    `json:"unit"` // "day" | "week"
	Points  []Point   `json:"points"`
	Compare []Compare `json:"compare"`
	// Dropped names a bar left out because it was not final yet (today's intraday bar, or the
	// still-running current week), so no average uses a price that is not settled.
	Dropped string `json:"dropped,omitempty"`
}

type Result struct {
	Currency string `json:"currency"`
	Daily    Series `json:"daily"`
	Weekly   Series `json:"weekly"`
}

var newYork = func() *time.Location {
	if l, err := time.LoadLocation("America/New_York"); err == nil {
		return l
	}
	return time.FixedZone("ET", -5*3600)
}()

// SMA returns the n-period simple moving average of xs; entries before the n-th value are nil.
// It never shortens the window: fewer than n values give no average at all.
func SMA(xs []float64, n int) []*float64 {
	out := make([]*float64, len(xs))
	if n <= 0 {
		return out
	}
	sum := 0.0
	for i, x := range xs {
		sum += x
		if i >= n {
			sum -= xs[i-n]
		}
		if i >= n-1 {
			v := sum / float64(n)
			out[i] = &v
		}
	}
	return out
}

// SettledDaily drops the last bar when it is today's session and the regular US session
// (16:00 New York) has not closed yet. Half-day sessions are treated conservatively (dropped until 16:00).
func SettledDaily(bars []yahoo.Bar, now time.Time) ([]yahoo.Bar, string) {
	if len(bars) == 0 {
		return bars, ""
	}
	ny := now.In(newYork)
	last := bars[len(bars)-1]
	if last.Date == ny.Format(time.DateOnly) && ny.Hour() < 16 {
		return bars[:len(bars)-1], last.Date
	}
	if last.Date > ny.Format(time.DateOnly) { // clock skew / bad data: never use a future bar
		return bars[:len(bars)-1], last.Date
	}
	return bars, ""
}

// weekStart is the Monday (YYYY-MM-DD) of the calendar week containing date.
func weekStart(date string) string {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7)).Format(time.DateOnly)
}

// Weekly aggregates settled daily bars into Monday–Sunday weeks; each week's close is the close
// of its last trading day, dated on that day (e.g. Thursday before a Good Friday). The current
// week is left out until it ends (Saturday 00:00 New York), since its close is not final.
func Weekly(daily []yahoo.Bar, now time.Time) ([]yahoo.Bar, string) {
	var out []yahoo.Bar
	var keys []string
	for _, b := range daily {
		k := weekStart(b.Date)
		if k == "" {
			continue
		}
		if n := len(keys); n > 0 && keys[n-1] == k {
			out[n-1] = yahoo.Bar{Date: b.Date, Close: b.Close}
			continue
		}
		keys = append(keys, k)
		out = append(out, yahoo.Bar{Date: b.Date, Close: b.Close})
	}
	if n := len(keys); n > 0 {
		monday, _ := time.ParseInLocation(time.DateOnly, keys[n-1], newYork)
		if now.Before(monday.AddDate(0, 0, 5)) { // Saturday 00:00 New York
			return out[:n-1], keys[n-1]
		}
	}
	return out, ""
}

func series(unit string, bars []yahoo.Bar, periods []int) Series {
	closes := make([]float64, len(bars))
	for i, b := range bars {
		closes[i] = b.Close
	}
	s := Series{Unit: unit, Points: make([]Point, len(bars))}
	for i, b := range bars {
		s.Points[i] = Point{Date: b.Date, Close: b.Close, SMA: map[int]*float64{}}
	}
	for _, n := range periods {
		avg := SMA(closes, n)
		for i := range bars {
			s.Points[i].SMA[n] = avg[i]
		}
		c := Compare{Period: n, Have: len(bars)}
		if len(bars) > 0 {
			last := bars[len(bars)-1]
			c.Date, c.Close, c.SMA = last.Date, last.Close, avg[len(bars)-1]
			if c.SMA != nil && *c.SMA > 0 {
				d := last.Close / *c.SMA - 1
				c.Deviation = &d
			}
		}
		s.Compare = append(s.Compare, c)
	}
	return s
}

// Build computes daily and weekly SMAs from Yahoo daily bars (ascending, New York dates).
// Non-positive closes are already filtered by the Yahoo client; they are skipped here too.
func Build(ch *yahoo.Chart, now time.Time) Result {
	var bars []yahoo.Bar
	for _, b := range ch.Bars {
		switch {
		case b.Close <= 0:
		case len(bars) > 0 && bars[len(bars)-1].Date == b.Date: // Yahoo sometimes repeats the live bar
			bars[len(bars)-1] = b
		case len(bars) > 0 && bars[len(bars)-1].Date > b.Date: // out of order: ignore
		default:
			bars = append(bars, b)
		}
	}
	daily, droppedDay := SettledDaily(bars, now)
	weekly, droppedWeek := Weekly(daily, now)
	r := Result{Currency: ch.Currency, Daily: series("day", daily, DailyPeriods), Weekly: series("week", weekly, WeeklyPeriods)}
	r.Daily.Dropped, r.Weekly.Dropped = droppedDay, droppedWeek // weekly: Monday of the running week
	return r
}
