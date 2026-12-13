package sec

import (
	"encoding/json"
	"testing"
)

// A retailer adds a 53rd week in FY 2024. Its next August quarter then
// moves nearly a week relative to the preceding year's July quarter.
func TestTTMUsesReportedFiscalEndsAndQuarterShares(t *testing.T) {
	ocf := []fact{}
	for _, p := range []struct{ start, end, form string }{
		{"2021-02-01", "2022-01-30", "10-K"},
		{"2022-01-31", "2022-07-31", "10-Q"}, {"2022-01-31", "2023-01-29", "10-K"},
		{"2023-01-30", "2023-07-30", "10-Q"}, {"2023-01-30", "2024-01-28", "10-K"},
		{"2024-01-29", "2024-07-28", "10-Q"}, {"2024-01-29", "2025-02-02", "10-K"},
		{"2025-02-03", "2025-08-03", "10-Q"}, {"2025-02-03", "2026-02-01", "10-K"},
		{"2026-02-02", "2026-08-02", "10-Q"},
	} {
		ocf = append(ocf, reportFact(p.start, p.end, p.end, dayAfter(p.end), p.form, 100))
	}
	shares := []fact{
		reportFact("2026-02-02", "2026-08-02", "", "2026-09-01", "10-Q", 114201000),
		reportFact("2026-05-04", "2026-08-02", "", "2026-09-01", "10-Q", 112919000),
	}
	facts := map[string]json.RawMessage{
		"NetCashProvidedByUsedInOperatingActivities":      shareTag("USD", ocf...),
		"WeightedAverageNumberOfDilutedSharesOutstanding": shareTag("shares", shares...),
	}
	c := buildCompany(factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": facts}}, 12)
	if c.Years[0].Debt != nil || c.Years[0].Cash != nil || c.Latest().Cash != nil || c.Latest().Debt != nil || c.Latest().NetCashQoQ != nil {
		t.Fatal("company with no balance tags produced cash or debt metrics")
	}
	if len(c.TTM) != 3 {
		t.Fatalf("got %d trailing periods, want 3", len(c.TTM))
	}
	for i, end := range []string{"2024-07-28", "2025-08-03", "2026-08-02"} {
		if c.TTM[i].End != end {
			t.Fatalf("trailing period %d ends on %s, want reported quarter %s", i, c.TTM[i].End, end)
		}
	}
	if s := c.Latest().Shares; s == nil || *s != 112919000 {
		t.Fatalf("latest shares should use the isolated quarter: %v", s)
	}
}
