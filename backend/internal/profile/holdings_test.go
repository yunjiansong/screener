package profile

import "testing"

func TestParseNasdaqHoldings(t *testing.T) {
	body := []byte(`{
  "data": {
    "ownershipSummary": {
      "SharesOutstandingPCT": {"label": "Institutional Ownership", "value": "76.98%"},
      "ShareoutstandingTotal": {"label": "Total Shares Outstanding (millions)", "value": "14,532"},
      "TotalHoldingsValue": {"label": "Total Value of Holdings (millions)", "value": "$3,985,320"}
    },
    "activePositions": {
      "rows": [
        {"positions": "Increased Positions", "holders": "2,727", "shares": "272,304,078"},
        {"positions": "Decreased Positions", "holders": "3,377", "shares": "254,433,390"},
        {"positions": "Held Positions", "holders": "398", "shares": "10,659,498,869"},
        {"positions": "Total Institutional Shares", "holders": "6,502", "shares": "11,186,236,337"}
      ]
    },
    "newSoldOutPositions": {
      "rows": [
        {"positions": "New Positions", "holders": "188", "shares": "36,993,081"},
        {"positions": "Sold Out Positions", "holders": "92", "shares": "16,215,346"}
      ]
    },
    "holdingsTransactions": {
      "totalRecords": "6502",
      "institutionalHolders": "6,502 Institutional Holders",
      "table": {
        "rows": [
          {"ownerName": "Vanguard Group Inc", "date": "12/31/2025", "sharesHeld": "1,426,283,914", "sharesChangePCT": "1.919%", "marketValue": "$508,142,170"},
          {"ownerName": "Blackrock, Inc.", "date": "9/30/2026", "sharesHeld": "1,157,077,341", "sharesChangePCT": "-0.509%", "marketValue": "$412,231,944"}
        ]
      }
    }
  }
}`)
	h, err := parseNasdaqHoldings(body, "AAPL")
	if err != nil {
		t.Fatal(err)
	}
	if h.Ownership < 0.769 || h.Ownership > 0.77 {
		t.Fatalf("ownership %v", h.Ownership)
	}
	if h.Holders != 6502 || h.AsOf != "2026-09-30" {
		t.Fatalf("holders=%d asOf=%s", h.Holders, h.AsOf)
	}
	if h.Held.Shares < 1e10 || len(h.Top) != 2 {
		t.Fatalf("held=%v top=%d", h.Held.Shares, len(h.Top))
	}
	if h.Stability.Label != "高" || h.Stability.StickyShare < 0.9 {
		t.Fatalf("stability %+v", h.Stability)
	}
	if h.Top[0].ChangePct == nil || *h.Top[0].ChangePct < 0.019 || *h.Top[0].ChangePct > 0.02 {
		t.Fatalf("top change %+v", h.Top[0].ChangePct)
	}
}

func TestComputeStabilityLow(t *testing.T) {
	h := &Holdings{
		Holders:    100,
		SharesHeld: 1000,
		Increased:  PositionMove{Holders: 40, Shares: 300},
		Decreased:  PositionMove{Holders: 40, Shares: 300},
		Held:       PositionMove{Holders: 10, Shares: 200},
		New:        PositionMove{Holders: 20, Shares: 100},
		SoldOut:    PositionMove{Holders: 25, Shares: 100},
	}
	s := computeStability(h)
	if s.Label == "高" || s.StickyShare > 0.3 {
		t.Fatalf("expected low/mid sticky, got %+v", s)
	}
}

func TestParseHelpers(t *testing.T) {
	if p, ok := parsePct("76.98%"); !ok || p < 0.769 || p > 0.77 {
		t.Fatalf("pct %v %v", p, ok)
	}
	if parseUSDate("9/30/2026") != "2026-09-30" {
		t.Fatal(parseUSDate("9/30/2026"))
	}
	if v, ok := parseMoneyMillions("$3,985,320"); !ok || v < 3.9e12 || v > 4e12 {
		t.Fatalf("millions %v %v", v, ok)
	}
}
