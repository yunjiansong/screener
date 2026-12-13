package sec

import (
	"strings"
	"testing"
)

func TestQuarterCapexRequiresMatchingQuarterCurrencyUnit(t *testing.T) {
	const source = `<table><tr><td>For the three months ended</td></tr>
<tr><td>September 30, 2025</td><td>September 30, 2026</td><td>September 30, 2026</td></tr>
<tr><td>RMB</td><td>RMB</td><td>US$</td></tr><tr><td>(In millions)</td></tr>
<tr><td>Less: Capital expenditures, net of related sales proceeds</td><td>(2,596</td><td>)</td><td>(5,531</td><td>)</td><td>(825</td></tr></table>`
	read := func(s string) *float64 { return quarterCapex([]byte(s), "2026-09-30", "CNY") }
	if v := read(source); v == nil || *v != 5531e6 {
		t.Fatal(v)
	}
	for _, s := range []string{strings.ReplaceAll(source, "three months", "twelve months"), strings.ReplaceAll(source, "millions", "thousands"), strings.ReplaceAll(source, "RMB", "US$"), strings.ReplaceAll(source, "5,531", "—"), source + strings.ReplaceAll(source, "5,531", "1,000")} {
		if read(s) != nil {
			t.Fatal("accepted incompatible table", s)
		}
	}
}

func TestQuarterFactsExtractsSBCAndRestrictedCash(t *testing.T) {
	const htmlDoc = `
	<p>Unaudited Interim Condensed Consolidated Balance Sheets (In millions, except otherwise noted)</p>
	<table>
		<tr><td>As of</td></tr>
		<tr><td>December 31, 2025</td><td>September 30, 2026</td><td>September 30, 2026</td></tr>
		<tr><td>RMB</td><td>RMB</td><td>US$</td></tr>
		<tr><td>Restricted cash</td><td>12,137</td><td>10,166</td><td>1,516</td></tr>
	</table>
	<p>Unaudited Reconciliation of GAAP and Non-GAAP Results (In millions, except percentage data)</p>
	<table>
		<tr><td>For the three months ended</td><td>For the nine months ended</td></tr>
		<tr><td>September 30, 2025</td><td>September 30, 2026</td><td>September 30, 2026</td><td>September 30, 2025</td><td>September 30, 2026</td><td>September 30, 2026</td></tr>
		<tr><td>RMB</td><td>RMB</td><td>US$</td><td>RMB</td><td>RMB</td><td>US$</td></tr>
		<tr><td>(Loss)/Income from operations</td><td>(1,051)</td><td>5,154</td><td>769</td><td>8,623</td><td>13,508</td><td>2,015</td></tr>
		<tr><td>Add: Share-based compensation</td><td>1,158</td><td>1,364</td><td>203</td><td>3,582</td><td>3,343</td><td>499</td></tr>
	</table>
	<table>
		<tr><td>For the three months ended</td><td>For the nine months ended</td></tr>
		<tr><td>September 30, 2025</td><td>September 30, 2026</td><td>September 30, 2026</td><td>September 30, 2025</td><td>September 30, 2026</td><td>September 30, 2026</td></tr>
		<tr><td>RMB</td><td>RMB</td><td>US$</td><td>RMB</td><td>RMB</td><td>US$</td></tr>
		<tr><td>Net income attributable to ordinary shareholders</td><td>5,000</td><td>6,000</td><td>900</td><td>15,000</td><td>16,000</td><td>2,400</td></tr>
		<tr><td>Add: Share-based compensation</td><td>1,078</td><td>1,102</td><td>164</td><td>3,306</td><td>2,848</td><td>425</td></tr>
	</table>`
	f := quarterFacts([]byte(htmlDoc), "2026-09-30", "CNY")
	if f.SBC == nil || *f.SBC != 1364e6 {
		t.Fatalf("SBC = %v, want 1364e6", f.SBC)
	}
	if f.RestrictedCash == nil || *f.RestrictedCash != 10166e6 {
		t.Fatalf("RestrictedCash = %v, want 10166e6", f.RestrictedCash)
	}
}
