package sec

import (
	"slices"
	"strings"
	"time"

	"stockscreener/internal/model"
)

// Replay annual tags in filing order. Comparative figures and amendments
// change the historical anchor only from their publication month onward.
func annualCashHistory(tags map[string][]fact, ends []string, names func(spec) []string, taxonomy string) map[string][]model.CashReport {
	type update struct {
		filed, end, tag string
		value           float64
	}
	var updates []update
	for tag, rows := range tags {
		for _, f := range rows {
			if !annualForms[f.Form] || f.Filed < f.End || !yearLong(f.Start, f.End) {
				continue
			}
			if _, ok := slices.BinarySearch(ends, f.End); !ok {
				continue
			}
			if _, err := time.Parse(time.DateOnly, f.Filed); err != nil {
				continue
			}
			updates = append(updates, update{f.Filed, f.End, tag, f.Val})
		}
	}
	slices.SortStableFunc(updates, func(a, b update) int { return strings.Compare(a.filed, b.filed) })
	history := make(map[string][]model.CashReport)
	values := map[string]map[string]float64{}
	for len(updates) > 0 {
		filed := updates[0].filed
		// Apply all tags on this date together. Match annualValues' first-wins
		// tie break for duplicate observations of one tag.
		n := 1
		for n < len(updates) && updates[n].filed == filed {
			n++
		}
		for i := n - 1; i >= 0; i-- {
			u := updates[i]
			if values[u.end] == nil {
				values[u.end] = map[string]float64{}
			}
			values[u.end][u.tag] = u.value
		}
		updates = updates[n:]
		var ratios []float64
		for _, end := range ends {
			row := values[end]
			if row == nil {
				continue
			}
			get := func(field string) *float64 {
				s := specs[field]
				var result *float64
				for _, tag := range names(s) {
					if v, ok := row[tag]; ok {
						switch {
						case result == nil:
							result = model.F(v)
						case s.sumGAAP && taxonomy == "us-gaap":
							*result += v
						case s.max && v > *result:
							*result = v
						}
					}
				}
				return result
			}
			ocf := get("ocf")
			if ocf == nil {
				continue
			}
			report := model.CashReport{Filed: filed}
			revenue := get("revenue")
			if capex := maxOf(get("capex"), get("capex_agg")); capex != nil {
				report.FCF = model.F(*ocf - *capex)
				if sbc := get("sbc"); sbc != nil {
					report.OwnerFCF = model.F(*report.FCF - *sbc)
				}
				if revenue != nil && *revenue > 0 {
					ratios = append(ratios, *capex / *revenue)
				}
			} else if len(ratios) > 0 && revenue != nil && *revenue > 0 {
				// Only earlier fiscal years already public on this date are eligible.
				slices.Sort(ratios)
				report.FCF = model.F(*ocf - medianCapexRatio(ratios)**revenue)
				report.Imputed = true
			}
			versions := history[end]
			if n := len(versions); n > 0 {
				last := versions[n-1]
				if last.Imputed == report.Imputed && sameAmount(last.FCF, report.FCF) && sameAmount(last.OwnerFCF, report.OwnerFCF) {
					continue
				}
			}
			history[end] = append(versions, report)
		}
	}
	return history
}

func sameAmount(a, b *float64) bool { return a == b || a != nil && b != nil && *a == *b }
