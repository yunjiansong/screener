package sec

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/screen"
	"stockscreener/internal/yahoo"

	"stockscreener/internal/model"
)

func shareTag(unit string, facts ...fact) json.RawMessage {
	raw, err := json.Marshal(concept{Units: map[string][]fact{unit: facts}})
	if err != nil {
		panic(err)
	}
	return raw
}

func reportFact(start, end, accession, filed, form string, v float64) fact {
	return fact{Start: start, End: end, Accession: accession, Filed: filed, Form: form, Val: v}
}

func annualReport(year string, v float64) fact {
	return reportFact(year+"-01-01", year+"-12-31", "2025-K", "2026-02-10", "10-K", v)
}

func TestShareComparisonsAndSplits(t *testing.T) {
	const tag = "CommonStockSharesOutstanding"
	for _, tc := range []struct {
		name                              string
		original, comparative, end, split float64
		originalAvailable                 bool
		wantPrior                         float64 // zero means unknown
	}{
		{"no net shrinkage", 100, 100, 100, 0, true, 100},
		{"ordinary repurchase", 100, 100, 93, 0, true, 100},
		{"stock acquisition", 100, 100, 210, 0, true, 100},
		{"unverified fractional split", 100, 100, 150, 0, true, 0},
		{"large documented repurchase", 100, 100, 70, 0, true, 100},
		{"2 for 1 not restated", 100, 100, 200, 2, true, 200},
		{"2 for 1 already restated", 100, 200, 200, 2, true, 200},
		{"3 for 2 and genuine shrinkage", 100, 150, 144, 1.5, true, 150},
		{"reverse split", 100, 100, 10, 0.1, true, 10},
		{"split basis cannot be verified", 100, 100, 150, 1.5, false, 0},
		{"unexplained jump", 100, 100, 200, 0, true, 0},
		{"inconsistent restatement", 100, 130, 200, 2, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := map[string]json.RawMessage{"NetCashProvidedByUsedInOperatingActivities": shareTag("USD", annualReport("2024", 80), annualReport("2025", 100))}
			shares := []fact{
				reportFact("", "2024-12-31", "2025-K", "2026-02-10", "10-K", tc.comparative),
				reportFact("", "2025-12-31", "2025-K", "2026-02-10", "10-K", tc.end),
			}
			if tc.originalAvailable {
				shares = append(shares, reportFact("", "2024-12-31", "2024-K", "2025-02-10", "10-K", tc.original))
			}
			fs[tag] = shareTag("shares", shares...)
			if tc.split != 0 {
				event := reportFact("", "2025-06-01", "2025-K", "2026-02-10", "10-K", tc.split)
				fs["StockholdersEquityNoteStockSplitConversionRatio1"] = shareTag("pure", event, event)
			}
			if tc.name == "stock acquisition" {
				fs["StockIssuedDuringPeriodSharesAcquisitions"] = shareTag("shares", annualReport("2025", tc.end-tc.original))
			}
			if tc.name == "large documented repurchase" {
				fs["StockRepurchasedDuringPeriodShares"] = shareTag("shares", annualReport("2025", tc.original-tc.end))
			}
			ff := factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": fs}}
			y := buildCompany(ff, 6).Latest()
			p := y.ShareComparison
			if tc.wantPrior == 0 {
				if p != nil {
					t.Fatalf("unexpected share comparison: %+v", p)
				}
			} else if p == nil || p.Basis != "outstanding" || p.Current != tc.end || p.Prior != tc.wantPrior || p.PriorEnd != "2024-12-31" || p.Accession != "2025-K" {
				t.Fatalf("unexpected share comparison: %+v", p)
			}
			if y.ShareIssuance != nil {
				t.Fatalf("share movement produced cash issuance")
			}
		})
	}
}

func TestShareComparisonBasis(t *testing.T) {
	prev := reportFact("", "2024-12-31", "2025-K", "2026-02-10", "10-K", 100)
	cur := reportFact("", "2025-12-31", "2025-K", "2026-02-10", "10-K", 99)
	fs := map[string]json.RawMessage{
		"NetCashProvidedByUsedInOperatingActivities":      shareTag("CNY", annualReport("2024", 80), annualReport("2025", 100)),
		"CommonStockSharesOutstanding":                    shareTag("shares", prev, cur),
		"WeightedAverageNumberOfSharesOutstandingBasic":   shareTag("shares", annualReport("2024", 100), annualReport("2025", 104)),
		"WeightedAverageNumberOfDilutedSharesOutstanding": shareTag("shares", annualReport("2024", 100), annualReport("2025", 106)),
		"CommonStockSharesIssued":                         shareTag("shares", prev, cur),
		"ProceedsFromStockOptionsExercised":               shareTag("CNY", annualReport("2025", 30)),
	}
	// An ADR cover count (or shares issued including treasury shares) must never substitute
	// for ordinary shares outstanding. The depositary ratio changes in the comparative.
	ads := cur
	ads.Val = 50
	ff := factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": fs, "dei": {"EntityCommonStockSharesOutstanding": shareTag("shares", prev, ads)}}}
	check := func(basis string, current float64) {
		t.Helper()
		y := buildCompany(ff, 6).Latest()
		if y.ShareIssuance != nil {
			t.Fatal("option proceeds treated as total issuance")
		}
		p := y.ShareComparison
		if basis == "" {
			if p != nil {
				t.Fatalf("expected unknown, got %+v", p)
			}
		} else if p == nil || p.Basis != basis || p.Current != current {
			t.Fatalf("expected %s %g, got %+v", basis, current, p)
		}
	}
	check("outstanding", 99)
	conflict := cur
	conflict.Val = 80
	fs["CommonStockSharesOutstanding"] = shareTag("shares", prev, cur, conflict)
	check("basicAverage", 104)
	prev.Accession = "2024-K"
	fs["CommonStockSharesOutstanding"] = shareTag("shares", prev, cur)
	delete(fs, "WeightedAverageNumberOfSharesOutstandingBasic")
	check("dilutedAverage", 106)
	delete(fs, "WeightedAverageNumberOfDilutedSharesOutstanding")
	check("", 0)
	fs["CommonStockSharesOutstanding"] = shareTag("ADS", cur, prev)
	check("", 0)
}

func TestShareholderFiscalAndQuarterlyCash(t *testing.T) {
	q := func(year string, n float64) fact {
		return reportFact(year+"-01-01", year+"-06-30", "2026-Q2", "2026-08-10", "10-Q", n)
	}
	flows := func(full, last, this float64) json.RawMessage {
		return shareTag("USD", annualReport("2024", full), annualReport("2025", full), q("2025", last), q("2026", this))
	}
	s1, s2 := q("2025", 99), q("2026", 98)
	s1.Start, s2.Start = "2025-04-01", "2026-04-01"
	fs := map[string]json.RawMessage{
		"NetCashProvidedByUsedInOperatingActivities":    flows(200, 100, 110),
		"ProceedsFromIssuanceOrSaleOfEquity":            flows(20, 8, 12),
		"PaymentsForRepurchaseOfEquity":                 flows(100, 40, 50),
		"PaymentsOfDividends":                           flows(10, 4, 5),
		"ProceedsFromStockOptionsExercised":             flows(4, 2, 3),
		"WeightedAverageNumberOfSharesOutstandingBasic": shareTag("shares", s1, s2, q("2026", 300), q("2025", 150)),
	}
	ff := factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": fs}}
	result := func() model.Year { return buildCompany(ff, 6).Latest() }
	y := result()
	if !y.TTM || y.ShareIssuance == nil || *y.ShareIssuance != 24 || y.Buyback == nil || *y.Buyback != 110 || y.Dividends == nil || *y.Dividends != 11 {
		t.Fatalf("TTM flows: %+v", y)
	}
	if p := y.ShareComparison; p == nil || p.Basis != "basicAverage" || p.Current != 98 || p.Prior != 99 {
		t.Fatalf("quarterly shares mixed YTD and single-quarter means: %+v", p)
	}
	fs["ProceedsFromIssuanceOrSaleOfEquity"] = shareTag("USD", annualReport("2025", 20), q("2026", 12))
	fs["PaymentsForRepurchaseOfEquity"] = shareTag("USD", annualReport("2025", 100), q("2026", 50))
	fs["PaymentsForRepurchaseOfCommonStock"] = shareTag("USD", q("2025", 40))
	y = result()
	if y.ShareIssuance != nil || y.Buyback != nil {
		t.Fatal("missing prior YTD or mixed cash flow scopes treated as complete")
	}
}

func TestShareholderIFRSCashAndShares(t *testing.T) {
	a := func(year string, v float64) fact { f := annualReport(year, v); f.Form = "20-F"; return f }
	prior, cur := a("2024", 100), a("2025", 95)
	prior.Start, cur.Start = "", ""
	fs := map[string]json.RawMessage{
		"CashFlowsFromUsedInOperatingActivities": shareTag("DKK", a("2024", 100), a("2025", 200)),
		"NumberOfSharesOutstanding":              shareTag("shares", prior, cur),
		"ProceedsFromIssuingShares":              shareTag("DKK", a("2025", 24)),
	}
	ff := factsFile{Facts: map[string]map[string]json.RawMessage{"ifrs-full": fs}}
	y := buildCompany(ff, 6).Latest()
	if p := y.ShareComparison; p == nil || p.Basis != "outstanding" || math.Abs(p.Current/p.Prior-0.95) > 1e-9 || y.ShareIssuance == nil || *y.ShareIssuance != 24 {
		t.Fatalf("IFRS flows/shares: %+v", y)
	}
	fs["ProceedsFromExerciseOfOptions"] = shareTag("DKK", a("2025", 5))
	if buildCompany(ff, 6).Latest().ShareIssuance != nil {
		t.Fatal("separate cash proceeds of uncertain scope")
	}
}

func TestShareholderCommonStockCashScope(t *testing.T) {
	amount := func(v float64) json.RawMessage { return shareTag("USD", annualReport("2025", v)) }
	fs := map[string]json.RawMessage{
		"NetCashProvidedByUsedInOperatingActivities": amount(200),
		"ProceedsFromIssuanceOfCommonStock":          amount(30),
		"PaymentsForRepurchaseOfEquity":              amount(110),
		"PaymentsForRepurchaseOfCommonStock":         amount(100),
		"PaymentsOfDividends":                        amount(25),
	}
	ff := factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": fs}}
	y := buildCompany(ff, 6).Latest()
	if p := y.CommonStockCash; y.ShareIssuance != nil || p == nil || p.Proceeds != 30 || p.Repurchases != 100 || p.Dividends != nil {
		t.Fatalf("common-stock scope mixed with total equity: %+v", y)
	}
	fs["ProceedsFromStockOptionsExercised"] = amount(2)
	if buildCompany(ff, 6).Latest().CommonStockCash != nil {
		t.Fatal("ambiguous option proceeds treated as complete")
	}
	fs["ProceedsFromIssuanceOrSaleOfEquity"] = amount(32)
	y = buildCompany(ff, 6).Latest()
	if y.ShareIssuance == nil || *y.ShareIssuance != 32 || y.CommonStockCash != nil {
		t.Fatal("reported total should win without double counting options")
	}
}

func TestShareholderUndisclosedCashIsNotZero(t *testing.T) {
	fs := map[string]json.RawMessage{
		"NetCashProvidedByUsedInOperatingActivities": shareTag("USD", annualReport("2025", 100)),
		"PaymentsForRepurchaseOfEquity":              json.RawMessage(`{"units":{"USD":[{"start":"2025-01-01","end":"2025-12-31","form":"10-K","filed":"2026-02-10","val":null}]}}`),
		"ProceedsFromIssuanceOrSaleOfEquity":         json.RawMessage(`{"units":{"USD":[{"start":"2025-01-01","end":"2025-12-31","form":"10-K","filed":"2026-02-10"}]}}`),
		"PaymentsOfDividends":                        shareTag("USD", annualReport("2025", 0)),
	}
	y := buildCompany(factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": fs}}, 6).Latest()
	if y.Buyback != nil || y.ShareIssuance != nil || y.Dividends == nil || *y.Dividends != 0 {
		t.Fatal("null/missing amounts must stay unknown and a disclosed zero must survive")
	}
}

// Exercise the same parsed Company and market valuation consumed by the detail API.
func TestShareholderFlatSharesEndToEnd(t *testing.T) {
	prior, current := annualReport("2024", 100e6), annualReport("2025", 100e6)
	prior.Start, current.Start = "", ""
	fs := map[string]json.RawMessage{
		"NetCashProvidedByUsedInOperatingActivities": shareTag("USD", annualReport("2024", 200e6), annualReport("2025", 200e6)),
		"CommonStockSharesOutstanding":               shareTag("shares", prior, current),
		"PaymentsForRepurchaseOfCommonStock":         shareTag("USD", annualReport("2025", 100e6)),
		"PaymentsOfDividends":                        shareTag("USD", annualReport("2025", 20e6)),
		"ShareBasedCompensation":                     shareTag("USD", annualReport("2025", 200e6)),
	}
	c := buildCompany(factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": fs}}, 6)
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	ch := &yahoo.Chart{Currency: "USD", Price: 10}
	for i := 24; i >= 0; i-- {
		ch.Bars = append(ch.Bars, yahoo.Bar{Date: now.AddDate(0, -i, 0).Format(time.DateOnly), Close: 10})
	}
	m := &screen.Market{Chart: ch, MarketCaps: yahoo.MarketCaps{Latest: &yahoo.MarketCap{AsOf: "2026-05-31", Value: 1e9}}}
	e := screen.Evaluate(c, m, config.Default(), now)
	for _, g := range e.Analysis.Groups {
		if g.Title != "股东回报与稀释" {
			continue
		}
		want := map[string]*float64{"毛现金分配收益率": model.F(0.12), "期末在外股数同比": model.F(0), "净股东收益率（现金口径）": nil}
		for _, m := range g.Metrics {
			w, ok := want[m.Name]
			if !ok {
				continue
			}
			if (w == nil) != (m.Value == nil) || w != nil && math.Abs(*w-*m.Value) > 1e-10 {
				t.Errorf("%s = %v, want %v", m.Name, m.Value, w)
			}
			delete(want, m.Name)
		}
		if len(want) != 0 {
			t.Fatalf("missing metrics %v", want)
		}
		return
	}
	t.Fatal("missing shareholder group")
}
