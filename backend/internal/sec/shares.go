package sec

import (
	"encoding/json"
	"math"
	"time"

	"stockscreener/internal/model"
)

// Index one concept and one period type. A pair must come from the same accession:
// combining the latest facts for each year separately can cross a split restatement.
type shareIndex map[string]map[string]fact // period end -> accession -> fact

func indexShares(cc *concept, instant, quarter bool) shareIndex {
	idx := shareIndex{}
	if cc == nil {
		return idx
	}
	for _, f := range cc.Units["shares"] {
		if f.Accession == "" || f.Filed < f.End || (!annualForms[f.Form] && !quarterlyForms[f.Form]) || instant != (f.Start == "") {
			continue
		}
		if !instant {
			days := daysBetween(f.Start, f.End)
			if quarter && (days < 75 || days > 105) || !quarter && (days <= 340 || days >= 380) {
				continue
			}
		}
		if idx[f.End] == nil {
			idx[f.End] = map[string]fact{}
		}
		if old, ok := idx[f.End][f.Accession]; ok && (old.Start != f.Start || old.Val != f.Val) {
			f.Val = 0 // conflicting consolidated facts within the filing
		}
		idx[f.End][f.Accession] = f
	}
	return idx
}

// Period ends on a 52/53-week fiscal calendar can differ by a week year to year.
// Only a period end corroborated by the issuer's operating cash flow is eligible.
func fiscalEndNear(ends map[string]bool, target string) string {
	if ends[target] {
		return target
	}
	date := parseDay(target)
	for d := 1; d <= 7; d++ {
		before := date.AddDate(0, 0, -d).Format(time.DateOnly)
		after := date.AddDate(0, 0, d).Format(time.DateOnly)
		if ends[before] && ends[after] {
			return ""
		}
		if ends[before] {
			return before
		}
		if ends[after] {
			return after
		}
	}
	return ""
}

func splitEvents(cc *concept) map[string]float64 {
	events := map[string]float64{}
	if cc != nil {
		for _, f := range cc.Units["pure"] {
			if f.Val == 1 || f.End == "" {
				continue
			}
			ratio := f.Val
			if old, ok := events[f.End]; ok && old != ratio {
				ratio = 0 // ambiguous conversion
			}
			events[f.End] = ratio
		}
	}
	return events
}

// Restatements can already include a disclosed split. Check the original pre-split
// observation before applying any factor, including for reverse splits.
func comparablePrior(prior, current fact, versions map[string]fact, splits map[string]float64) float64 {
	factor, first := 1.0, ""
	for end, ratio := range splits {
		if prior.End < end && end <= current.End {
			factor *= ratio
			if first == "" || end < first {
				first = end
			}
		}
	}
	if first == "" {
		return prior.Val
	}
	for end := range splits {
		if current.End < end && end <= current.Filed {
			return 0 // a subsequent split could also have restated the comparative
		}
	}
	var original fact
	for _, f := range versions {
		if f.Filed < first && (f.Filed > original.Filed || f.Filed == original.Filed && f.Accession > original.Accession) {
			original = f
		}
	}
	if original.Val <= 0 || factor <= 0 {
		return 0
	}
	// Allow for rounding of the reported counts after conversion.
	closeTo := func(v float64) bool { return math.Abs(prior.Val-v) <= v*0.001 }
	switch {
	case closeTo(original.Val * factor):
		return prior.Val
	case closeTo(original.Val):
		return prior.Val * factor
	default:
		return 0
	}
}

// A large change may be genuine, for example a stock-financed acquisition. Accept
// it when a same-filing share movement reconciles the two balances to reporting precision.
func reconciledChange(movements []fact, prior, current fact, base float64) bool {
	start := dayAfter(prior.End)
	change := current.Val - base
	for _, f := range movements {
		if f.Accession == current.Accession && f.Start == start && f.End == current.End && math.Abs(f.Val-change) <= math.Abs(change)*0.001 {
			return true
		}
	}
	return false
}

func (idx shareIndex) compare(end, prev, basis string, splits map[string]float64, movements []fact) *model.ShareComparison {
	var current, prior fact
	for id, f := range idx[end] {
		p, ok := idx[prev][id]
		if ok && (f.Filed > current.Filed || f.Filed == current.Filed && id > current.Accession) {
			current, prior = f, p
		}
	}
	if current.Val <= 0 || prior.Val <= 0 {
		return nil
	}
	base := prior.Val
	if basis == "outstanding" {
		base = comparablePrior(prior, current, idx[prev], splits)
	}
	if base <= 0 {
		return nil
	}
	// A very large residual move needs reconciliation (unit change, untagged split or
	// acquisition). Never infer a split factor or an issuance cause from its size.
	if r := current.Val / base; r <= 0.8 || r >= 1.25 {
		if basis != "outstanding" || !reconciledChange(movements, prior, current, base) {
			return nil
		}
	}
	return &model.ShareComparison{Current: current.Val, Prior: base, CurrentEnd: end, PriorEnd: prev, Basis: basis, Accession: current.Accession}
}

func setShareComparisons(c *model.Company, facts map[string]json.RawMessage, annualOCF map[string]float64, ocfTags []string) {
	outstanding, basic, diluted := "CommonStockSharesOutstanding", "WeightedAverageNumberOfSharesOutstandingBasic", "WeightedAverageNumberOfDilutedSharesOutstanding"
	if c.Taxonomy == "ifrs-full" {
		outstanding, basic, diluted = "NumberOfSharesOutstanding", "WeightedAverageShares", "AdjustedWeightedAverageShares"
	}
	splits := splitEvents(decodeConcept(facts["StockholdersEquityNoteStockSplitConversionRatio1"]))
	var movements []fact
	for _, tag := range []string{"StockIssuedDuringPeriodSharesAcquisitions", "StockIssuedDuringPeriodSharesNewIssues", "StockRepurchasedDuringPeriodShares"} {
		if cc := decodeConcept(facts[tag]); cc != nil {
			for _, f := range cc.Units["shares"] {
				if f.Val <= 0 {
					continue
				}
				if tag == "StockRepurchasedDuringPeriodShares" {
					f.Val = -f.Val
				}
				movements = append(movements, f)
			}
		}
	}
	annualEnds, quarterEnds := map[string]bool{}, map[string]bool{}
	for end := range annualOCF {
		annualEnds[end] = true
	}
	if len(c.TTM) > 0 {
		for _, tag := range ocfTags {
			if cc := decodeConcept(facts[tag]); cc != nil {
				for _, f := range cc.Units[c.Currency] {
					if quarterlyForms[f.Form] && f.Start != "" {
						quarterEnds[f.End] = true
					}
				}
			}
		}
	}
	for _, src := range []struct{ tag, basis string }{{outstanding, "outstanding"}, {basic, "basicAverage"}, {diluted, "dilutedAverage"}} {
		cc := decodeConcept(facts[src.tag])
		for _, periods := range [][]model.Year{c.Years, c.TTM} {
			if len(periods) == 0 || cc == nil {
				continue
			}
			quarter := periods[0].TTM
			ends := annualEnds
			if quarter {
				ends = quarterEnds
			}
			idx := indexShares(cc, src.basis == "outstanding", quarter)
			for i := range periods {
				y := &periods[i]
				if y.ShareComparison == nil {
					end := fiscalEndNear(ends, y.End)
					prev := fiscalEndNear(ends, shiftYears(y.End, -1))
					y.ShareComparison = idx.compare(end, prev, src.basis, splits, movements)
				}
			}
		}
	}
}
