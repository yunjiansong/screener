package sec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"stockscreener/internal/model"
)

const (
	testAnnualAcc = "0001234567-26-000111"
	testAnnualDoc = `<html xmlns:x="http://www.xbrl.org/2003/instance" xmlns:ix="http://www.xbrl.org/2013/inlineXBRL">
<x:context id="prior"><x:entity><x:identifier>0000000042</x:identifier></x:entity><x:period><x:startDate>2024-01-01</x:startDate><x:endDate>2024-12-31</x:endDate></x:period></x:context>
<x:context id="fy"><x:entity><x:identifier>42</x:identifier></x:entity><x:period><x:startDate>2025-01-01</x:startDate><x:endDate>2025-12-31</x:endDate></x:period></x:context>
<x:context id="ads"><x:entity><x:identifier>42</x:identifier><x:segment/></x:entity><x:period><x:startDate>2025-01-01</x:startDate><x:endDate>2025-12-31</x:endDate></x:period></x:context>
<x:unit id="rmb"><x:measure>iso4217:CNY</x:measure></x:unit>
<x:unit id="us"><x:measure>iso4217:USD</x:measure></x:unit>
<ix:nonNumeric contextRef="fy" name="dei:DocumentType"><b>20-F</b></ix:nonNumeric>
<ix:nonNumeric contextRef="ads" name="dei:TradingSymbol"><b>EX</b></ix:nonNumeric>
<ix:nonNumeric contextRef="ads" name="dei:Security12bTitle">one American<br/>depositary share representing four Class&#160;A ordinary shares</ix:nonNumeric>
<ix:nonFraction contextRef="prior" name="us-gaap:NetCashProvidedByUsedInOperatingActivities" unitRef="rmb">25000</ix:nonFraction>
<ix:nonFraction contextRef="prior" name="ex:PaymentsToAcquirePropertyEquipmentAndSoftwareAndIntangibleAssets" unitRef="rmb">100</ix:nonFraction>
<ix:nonFraction contextRef="fy" name="us-gaap:NetCashProvidedByUsedInOperatingActivities" unitRef="rmb">50000</ix:nonFraction>
<ix:nonFraction contextRef="fy" name="us-gaap:ShareBasedCompensation" unitRef="rmb">700</ix:nonFraction>
<ix:nonFraction contextRef="fy" name="ex:PaymentsToAcquirePropertyEquipmentAndSoftwareAndIntangibleAssets" unitRef="rmb" scale="1">1,350</ix:nonFraction>
<ix:nonFraction contextRef="fy" name="ex:PaymentsToAcquirePropertyEquipmentAndSoftwareAndIntangibleAssets" unitRef="us">200</ix:nonFraction>
<ix:nonFraction contextRef="ads" name="ex:PaymentsToAcquirePropertyEquipmentAndSoftwareAndIntangibleAssets" unitRef="rmb">11000</ix:nonFraction>
</html>`
)

func annualTestIssuer() *model.Company {
	return &model.Company{
		CIK: 42, Currency: "CNY", Ticker: "EX",
		Years: []model.Year{
			{End: "2024-12-31", OCF: model.F(25000), CapexImputed: true, FCF: model.F(24800)},
			{End: "2025-12-31", OCF: model.F(50000), SBC: model.F(700), ShareComparison: &model.ShareComparison{
				Current: 500, CurrentEnd: "2025-12-31", Basis: "outstanding", Accession: testAnnualAcc,
			}},
		},
		CashHistory: map[string][]model.CashReport{
			"2024-12-31": {{Filed: "2025-04-11", Imputed: true, FCF: model.F(24800)}},
			"2025-12-31": {{Filed: "2026-04-18"}},
		},
	}
}

func TestAnnualFilingRecoversOnlyConsolidatedCashAndMatchingShares(t *testing.T) {
	c := annualTestIssuer()
	original := c.Years[1].ShareComparison
	if got := ApplyAnnualFiling(c, testAnnualAcc, []byte(testAnnualDoc)); got != 2 {
		t.Fatalf("recovered %d years", got)
	}
	if original.OrdinaryPerADS != 0 || c.Years[1].ShareComparison.OrdinaryPerADS != 4 {
		t.Fatal("expected a separate share comparison with the cover ratio")
	}
	previous, current := c.CashHistory["2024-12-31"], c.CashHistory["2025-12-31"]
	if len(previous) != 2 || *previous[0].FCF != 24800 || !previous[0].Imputed ||
		previous[1].Filed != "2026-04-18" || *previous[1].FCF != 24900 || c.Years[0].CapexImputed {
		t.Fatalf("comparison disclosed in subsequent filing: %+v", previous)
	}
	if len(current) != 1 || *current[0].OwnerFCF != 35800 || *c.Years[1].Capex != 13500 || *c.Years[1].FCF != 36500 ||
		c.Years[1].CapexAccession != testAnnualAcc || c.Years[0].CapexAccession != testAnnualAcc {
		t.Fatal("must use CNY consolidated cash at the disclosed scale")
	}
	if ApplyAnnualFiling(c, testAnnualAcc, []byte(testAnnualDoc)) != 0 {
		t.Fatal("already disclosed capex changed")
	}
}

func TestAnnualFilingRejectsUnrelatedOrAmbiguousFacts(t *testing.T) {
	c := annualTestIssuer()
	if ApplyAnnualFiling(c, "0001234567-26-000222", []byte(testAnnualDoc)) != 0 || c.Years[1].ShareComparison.OrdinaryPerADS != 0 {
		t.Fatal("accession from another filing was accepted")
	}
	for name, change := range map[string][2]string{
		"wrong issuer": {">42<", ">43<"},
		"wrong form":   {"20-F", "6-K"},
		"wrong period": {"2025-12-31", "2025-09-30"},
		"invalid xml":  {"</html>", ""},
	} {
		t.Run(name, func(t *testing.T) {
			c := annualTestIssuer()
			body := strings.ReplaceAll(testAnnualDoc, change[0], change[1])
			if ApplyAnnualFiling(c, testAnnualAcc, []byte(body)) != 0 || c.Years[1].ShareComparison.OrdinaryPerADS != 0 {
				t.Fatal("invalid document changed company data")
			}
		})
	}
}

func TestAnnualFilingDoesNotMixSecurityOrShareBasis(t *testing.T) {
	for name, change := range map[string][2]string{
		"symbol":           {">EX<", ">XYZ<"},
		"separate context": {`contextRef="ads" name="dei:TradingSymbol"`, `contextRef="fy" name="dei:TradingSymbol"`},
		"ambiguous ratio":  {"</html>", `<ix:nonNumeric contextRef="ads" name="dei:Security12bTitle">one ADS represents two ordinary shares</ix:nonNumeric></html>`},
		"ambiguous symbol": {"</html>", `<ix:nonNumeric contextRef="ads" name="dei:TradingSymbol">EX.B</ix:nonNumeric></html>`},
		"diluted":          {},
	} {
		t.Run(name, func(t *testing.T) {
			c := annualTestIssuer()
			if name == "diluted" {
				c.Years[1].ShareComparison.Basis = "dilutedAverage"
			}
			doc := strings.ReplaceAll(testAnnualDoc, change[0], change[1])
			if ApplyAnnualFiling(c, testAnnualAcc, []byte(doc)) != 2 || c.Years[1].ShareComparison.OrdinaryPerADS != 0 {
				t.Fatal("incorrectly matched ADS to ordinary shares")
			}
		})
	}
}

func TestAnnualFilingPreservesExistingAndUnverifiableCash(t *testing.T) {
	for name, change := range map[string][2]string{
		"conflicting amount": {"</html>", `<ix:nonFraction contextRef="fy" name="ex:PaymentsToAcquirePropertyEquipmentAndSoftwareAndIntangibleAssets" unitRef="rmb">23</ix:nonFraction></html>`},
		"bad scale":          {`scale="1"`, `scale="333"`},
		"wrong currency":     {"iso4217:CNY", "iso4217:EUR"},
		"negative amount":    {`scale="1"`, `sign="-"`},
		"wrong OCF":          {"50000", "51000"},
		"invalid date":       {},
		"ambiguous date":     {},
	} {
		t.Run(name, func(t *testing.T) {
			c := annualTestIssuer()
			c.Years[0].Capex, c.Years[0].CapexImputed = model.F(200), false
			c.CashHistory["2024-12-31"][0].Imputed = false
			h := c.CashHistory["2025-12-31"]
			switch name {
			case "invalid date":
				h[0].Filed = "2025-03-01"
			case "ambiguous date":
				c.CashHistory["2025-12-31"] = append(h, model.CashReport{Filed: "2026-04-30"})
			}
			doc := strings.ReplaceAll(testAnnualDoc, change[0], change[1])
			if ApplyAnnualFiling(c, testAnnualAcc, []byte(doc)) != 0 || *c.Years[0].Capex != 200 || c.Years[1].Capex != nil {
				t.Fatal("incorrectly replaced annual purchases")
			}
		})
	}
}

func TestAnnualFilingPDDFromCache(t *testing.T) {
	dir := os.Getenv("SEC_SAMPLE_CACHE")
	if dir == "" {
		t.Skip("SEC_SAMPLE_CACHE not set")
	}
	const acc = "0001104659-26-050727"
	body, err := os.ReadFile(filepath.Join(dir, "profile", "doc-"+acc+".htm"))
	if err != nil {
		t.Fatal(err)
	}
	cs, err := ParseFacts(filepath.Join(dir, "sec", "companyfacts.zip"), []Listing{{CIK: 1737806, Ticker: "PDD"}}, 12)
	if err != nil {
		t.Fatal(err)
	}
	c := cs[1737806]
	if n := ApplyAnnualFiling(c, acc, body); n != 3 {
		t.Fatalf("expected three annual purchases, got %d", n)
	}
	for i, expected := range []float64{583879000, 967137000, 1145077000} {
		y := c.Years[len(c.Years)-3+i]
		if y.CapexImputed || !sameAmount(y.Capex, &expected) {
			t.Fatalf("unexpected capex for %s", y.End)
		}
		h := c.CashHistory[y.End]
		if r := h[len(h)-1]; r.Filed != "2026-04-29" || r.Imputed || !sameAmount(r.FCF, y.FCF) || r.OwnerFCF == nil {
			t.Fatalf("unexpected historical report for %s: %+v", y.End, r)
		}
	}
	y := c.Years[len(c.Years)-1]
	if y.ShareComparison.OrdinaryPerADS != 4 || *y.FCF != 105793613000 || *c.CashHistory[y.End][0].OwnerFCF != 97856642000 {
		t.Fatalf("incorrect 20-F enrichment: %+v", y)
	}
}
