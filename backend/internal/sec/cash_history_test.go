package sec

import (
	"encoding/json"
	"testing"
)

func TestCashHistoryReplaysOnlyPublishedFacts(t *testing.T) {
	fy := func(year, date string, v float64) fact {
		return reportFact(year+"-01-01", year+"-12-31", "", date, "10-K", v)
	}
	facts := map[string]json.RawMessage{
		"NetCashProvidedByUsedInOperatingActivities": shareTag("USD", fy("2023", "2025-05-01", 90), fy("2023", "2024-02-10", 80), fy("2024", "2025-02-01", 100), fy("2025", "2026-02-01", 200)),
		"PaymentsToAcquirePropertyPlantAndEquipment": shareTag("USD", fy("2023", "2024-02-10", 8), fy("2025", "2026-02-01", 70)),
		"PaymentsToDevelopSoftware":                  shareTag("USD", fy("2023", "2024-02-10", 2)),
		"ShareBasedCompensation":                     shareTag("USD", fy("2023", "2024-02-10", 5)),
		"Revenues":                                   shareTag("USD", fy("2023", "2024-02-10", 100), fy("2024", "2025-02-01", 200), fy("2025", "2026-02-01", 300)),
	}
	c := buildCompany(factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": facts}}, 12)
	rev := c.CashHistory["2023-12-31"]
	if len(rev) != 2 || rev[0].Filed != "2024-02-10" || *rev[0].FCF != 70 || *rev[0].OwnerFCF != 65 || rev[1].Filed != "2025-05-01" || *rev[1].FCF != 80 || *rev[1].OwnerFCF != 75 {
		t.Fatalf("incorrect versions %+v", rev)
	}
	est := c.CashHistory["2024-12-31"]
	if len(est) != 1 || !est[0].Imputed || *est[0].FCF != 80 || est[0].OwnerFCF != nil {
		t.Fatalf("future capex leaked into estimate %+v", est)
	}
	if *c.Years[0].FCF != 80 {
		t.Fatal("current financials should include restatements")
	}
}

func TestImputedCapexUsesMidpointForEvenNumberOfRatios(t *testing.T) {
	fy := func(year string, v float64) fact {
		return reportFact(year+"-01-01", year+"-12-31", "", year+"-12-31", "10-K", v)
	}
	facts := map[string]json.RawMessage{
		"NetCashProvidedByUsedInOperatingActivities": shareTag("USD", fy("2023", 40), fy("2024", 40), fy("2025", 40)),
		"PaymentsToAcquirePropertyPlantAndEquipment": shareTag("USD", fy("2023", 10), fy("2024", 30)),
		"Revenues": shareTag("USD", fy("2023", 100), fy("2024", 100), fy("2025", 100)),
	}
	c := buildCompany(factsFile{Facts: map[string]map[string]json.RawMessage{"us-gaap": facts}}, 12)
	y := c.Latest()
	h := c.CashHistory[y.End]
	if !y.CapexImputed || y.FCF == nil || *y.FCF != 20 || len(h) != 1 || !h[0].Imputed || h[0].FCF == nil || *h[0].FCF != 20 {
		t.Fatal("10% and 30% historical intensities should imply 20% capex and 20 FCF in both current and historical valuations")
	}
}
