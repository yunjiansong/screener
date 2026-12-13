package sec

import (
	"encoding/json"
	"slices"
	"time"

	"stockscreener/internal/model"
)

// Trailing-twelve-month periods from quarterly (10-Q) filings.
//
// 10-Q cash-flow statements are year-to-date, so for a quarter ending E inside fiscal year F+1:
//
//	TTM(E) = FY(F) + YTD(E) − YTD(E − 1 year)
//
// The same identity one and two years back gives three non-overlapping 12-month periods that
// all end in E's month, which is what "the last three years" should mean once a quarter is out.
// Foreign private issuers (20-F / 40-F) file no 10-Q, so they get no TTM.

var quarterlyForms = map[string]bool{"10-Q": true, "10-Q/A": true}

type span struct{ start, end string }

// durations collects every duration fact (any form) by start/end; the latest filing wins.
func durations(cc *concept, unit string) map[span]float64 {
	out := map[span]float64{}
	if cc == nil {
		return out
	}
	filed := map[span]string{}
	for _, f := range cc.Units[unit] {
		if f.Start == "" {
			continue
		}
		k := span{f.Start, f.End}
		if f.Filed > filed[k] {
			out[k], filed[k] = f.Val, f.Filed
		}
	}
	return out
}

func instants(cc *concept, unit string) map[string]float64 {
	out := map[string]float64{}
	if cc == nil {
		return out
	}
	filed := map[string]string{}
	for _, f := range cc.Units[unit] {
		if f.Start != "" {
			continue
		}
		if f.Filed > filed[f.End] {
			out[f.End], filed[f.End] = f.Val, f.Filed
		}
	}
	return out
}

func parseDay(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}

func daysBetween(a, b string) int { return int(parseDay(b).Sub(parseDay(a)).Hours() / 24) }

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// lookup finds a duration whose end is within tolEnd days of end and whose start is within
// 7 days of start (52/53-week fiscal calendars drift by a few days).
func lookup(m map[span]float64, start, end string, tolEnd int) (float64, bool) {
	if v, ok := m[span{start, end}]; ok {
		return v, true
	}
	best, found, bestDist := 0.0, false, 1<<30
	var bestSpan span
	for k, v := range m {
		de, ds := abs(daysBetween(k.end, end)), abs(daysBetween(k.start, start))
		if de > tolEnd || ds > 7 {
			continue
		}
		distance := de + ds
		if distance < bestDist || distance == bestDist && (k.end < bestSpan.end || k.end == bestSpan.end && k.start > bestSpan.start) {
			best, found, bestDist, bestSpan = v, true, distance, k
		}
	}
	return best, found
}

// fyBefore returns the latest fiscal year end strictly before date (within ~a year).
func fyBefore(fyEnds []string, date string) string {
	for i := len(fyEnds) - 1; i >= 0; i-- {
		if fyEnds[i] < date {
			if daysBetween(fyEnds[i], date) <= 372 {
				return fyEnds[i]
			}
			return ""
		}
	}
	return ""
}

func shiftYears(date string, n int) string {
	return parseDay(date).AddDate(n, 0, 0).Format(time.DateOnly)
}

func dayAfter(date string) string { return parseDay(date).AddDate(0, 0, 1).Format(time.DateOnly) }

// buildTTM returns up to three TTM periods (ascending) ending at the latest 10-Q quarter,
// or nil when the latest filing is the annual report itself.
func buildTTM(facts map[string]json.RawMessage, conceptsFor func(spec) []string, taxonomy, currency string,
	annual map[string]map[string]float64, years []model.Year) []model.Year {
	if len(years) == 0 {
		return nil
	}
	fyEnds := make([]string, 0, len(annual["ocf"]))
	for end := range annual["ocf"] {
		fyEnds = append(fyEnds, end)
	}
	slices.Sort(fyEnds)
	lastFY := fyEnds[len(fyEnds)-1]

	// Latest quarter: the newest 10-Q year-to-date OCF fact that starts right after a fiscal year end.
	latest := ""
	quarterEnds := map[string]bool{}
	for _, name := range conceptsFor(specs["ocf"]) {
		cc := decodeConcept(facts[name])
		if cc == nil {
			continue
		}
		for _, f := range cc.Units[currency] {
			if !quarterlyForms[f.Form] || f.Start == "" || f.Start >= f.End || daysBetween(f.Start, f.End) >= 340 {
				continue
			}
			quarterEnds[f.End] = true
			if f.End > lastFY && f.End > latest && abs(daysBetween(lastFY, f.Start)-1) <= 7 {
				latest = f.End
			}
		}
	}
	if latest == "" {
		return nil
	}

	flows := map[string]map[span]float64{}
	points := map[string]map[string]float64{}
	for field, s := range specs {
		unit := currency
		if s.shares {
			unit = "shares"
		}
		if s.instant {
			merged := map[string]float64{}
			for _, name := range conceptsFor(s) {
				for end, v := range instants(decodeConcept(facts[name]), unit) {
					if old, ok := merged[end]; !ok || (s.max && v > old) {
						merged[end] = v
					}
				}
			}
			points[field] = merged
			continue
		}
		merged := map[span]float64{}
		for _, name := range conceptsFor(s) {
			cc := s.concept(facts[name])
			spans := durations(cc, unit)
			if s.strictFlow && len(conceptsFor(s)) > 1 {
				// Preserve each scope for FY + YTD - prior YTD (e.g. total vs common dividends).
				annual[name], flows[name] = annualValues(cc, unit, false), spans
			}
			for k, v := range spans {
				old, ok := merged[k]
				switch {
				case !ok:
					merged[k] = v
				case s.sumGAAP && taxonomy == "us-gaap":
					merged[k] = old + v
				case s.max && v > old:
					merged[k] = v
				}
			}
		}
		flows[field] = merged
	}

	// ttmFlow computes FY(F) + YTD(E) − YTD(E−1y) for one field; false if any piece is missing.
	ttmFlow := func(field, end string) (float64, bool) {
		fy := fyBefore(fyEnds, end)
		priorEnd := fiscalEndNear(quarterEnds, shiftYears(end, -1))
		fyPrev := fyBefore(fyEnds, priorEnd)
		if fy == "" || fyPrev == "" {
			return 0, false
		}
		full, ok := annual[field][fy]
		if !ok {
			return 0, false
		}
		cur, ok1 := lookup(flows[field], dayAfter(fy), end, 3)
		prev, ok2 := lookup(flows[field], dayAfter(fyPrev), priorEnd, 3)
		if !ok1 || !ok2 {
			return 0, false
		}
		return full + cur - prev, true
	}
	opt := func(field, end string) *float64 {
		if s := specs[field]; s.strictFlow && len(conceptsFor(s)) > 1 {
			for _, name := range conceptsFor(s) {
				if v, ok := ttmFlow(name, end); ok {
					return model.F(v)
				}
			}
			return nil
		}
		if v, ok := ttmFlow(field, end); ok {
			return model.F(v)
		}
		return nil
	}
	point := func(field, end string) *float64 {
		for d := 0; d <= 10; d++ { // instants of the comparable quarter may be dated a few days apart
			for _, e := range []string{parseDay(end).AddDate(0, 0, -d).Format(time.DateOnly), parseDay(end).AddDate(0, 0, d).Format(time.DateOnly)} {
				if v, ok := points[field][e]; ok {
					return model.F(v)
				}
			}
		}
		return nil
	}
	// Capex intensity from annual data, for quarters where capex is untagged.
	var ratios []float64
	for _, y := range years {
		if y.Capex != nil && !y.CapexImputed && y.Revenue != nil && *y.Revenue > 0 {
			ratios = append(ratios, *y.Capex / *y.Revenue)
		}
	}
	slices.Sort(ratios)

	var out []model.Year
	for k := 2; k >= 0; k-- {
		end := fiscalEndNear(quarterEnds, shiftYears(latest, -k))
		ocf, ok := ttmFlow("ocf", end)
		if !ok {
			out = nil // keep only a consecutive suffix ending with the latest quarter
			continue
		}
		y := model.Year{End: end, TTM: true, OCF: model.F(ocf), Revenue: opt("revenue", end), OpIncome: opt("op_income", end),
			NetIncome: opt("net_income", end), GrossProfit: opt("gross", end)}
		if cogs := opt("cogs", end); y.GrossProfit == nil && cogs != nil && y.Revenue != nil {
			y.GrossProfit = model.F(*y.Revenue - *cogs)
		}
		y.Capex = maxOf(opt("capex", end), opt("capex_agg", end))
		capex := orZero(y.Capex)
		if y.Capex == nil && len(ratios) > 0 && y.Revenue != nil {
			capex, y.CapexImputed = medianCapexRatio(ratios)**y.Revenue, true
		}
		y.FCF = model.F(ocf - capex)
		y.Cash = cashBalance(point, end)
		y.Equity = point("equity", end)
		y.Debt = debt(point, end)
		setExtras(&y, func(f string) *float64 {
			if specs[f].instant {
				return point(f, end)
			}
			return opt(f, end)
		})
		// Only compare balance sheets about one fiscal quarter apart.
		var quarterStart string
		for s, value := range flows["sbc"] {
			if s.end == end && daysBetween(s.start, s.end) >= 70 && daysBetween(s.start, s.end) <= 105 && s.start > quarterStart {
				quarterStart = s.start
				y.QuarterSBC = model.F(value)
			}
		}
		streak := 0
		for i := 0; i < 2; i++ {
			current := parseDay(end).AddDate(0, -3*i, 0).Format(time.DateOnly)
			prior := parseDay(end).AddDate(0, -3*(i+1), 0).Format(time.DateOnly)
			cash, oldCash := cashBalance(point, current), cashBalance(point, prior)
			debtNow, oldDebt := debt(point, current), debt(point, prior)
			if cash == nil || oldCash == nil || debtNow == nil || oldDebt == nil {
				break
			}
			net, oldNet := *cash-*debtNow, *oldCash-*oldDebt
			if oldNet <= 0 {
				break
			}
			delta := net/oldNet - 1
			if i == 0 {
				y.NetCashQoQ = model.F(delta)
			}
			if delta >= -0.1 || *debtNow <= *oldDebt {
				break
			}
			streak++
		}
		y.CashStress = streak == 2
		// Match the isolated-quarter basis used by Yahoo. A 10-Q can disclose both
		// year-to-date and quarterly weighted shares for the same closing date.
		shareStart := ""
		for period, shares := range flows["shares"] {
			if period.end != end || period.start <= shareStart || shares <= 0 {
				continue
			}
			if days := daysBetween(period.start, end); days >= 75 && days <= 105 {
				shareStart = period.start
				y.Shares = model.F(shares)
			}
		}
		out = append(out, y)
	}
	// Only the latest period is required; earlier ones are dropped if a gap breaks the series.
	if len(out) == 0 || out[len(out)-1].End != latest {
		return nil
	}
	return out
}

// Foreign filers can disclose individual tagged quarters without filing a US 10-Q.
func foreignQuarterFacts(facts map[string]json.RawMessage, names func(spec) []string, taxonomy, currency, fy string) map[string]model.QuarterOverride {
	values := map[string]map[string]float64{}
	for _, field := range []string{"capex", "capex_agg", "sbc", "restricted"} {
		s := specs[field]
		s.strictFlow = true
		dst := map[string]float64{}
		for _, tag := range names(s) {
			cc := s.concept(facts[tag])
			byEnd := map[string]float64{}
			if s.instant {
				byEnd = instants(cc, currency)
			} else {
				for period, v := range durations(cc, currency) {
					days := daysBetween(period.start, period.end)
					if days >= 70 && days <= 110 {
						byEnd[period.end] = v
					}
				}
			}
			for end, v := range byEnd {
				if end < fy || v < 0 {
					continue
				}
				if old, ok := dst[end]; !ok {
					dst[end] = v
				} else if s.sumGAAP && taxonomy == "us-gaap" {
					dst[end] = old + v
				}
			}
		}
		values[field] = dst
	}
	out := map[string]model.QuarterOverride{}
	for field, vs := range values {
		for date, v := range vs {
			o := out[date]
			o.End = date
			switch field {
			case "capex", "capex_agg":
				if o.Capex == nil || v > *o.Capex {
					o.Capex = model.F(v)
				}
			case "sbc":
				o.SBC = model.F(v)
			case "restricted":
				o.RestrictedCash = model.F(v)
			}
			out[date] = o
		}
	}
	return out
}
