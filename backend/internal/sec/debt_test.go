package sec

import "testing"

func TestDebtFallbacks(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		tags map[string]*float64
		want float64
	}{
		{"noncurrent + current portion + short-term", map[string]*float64{"lt_debt_nc": f(80), "lt_debt_c": f(5), "st_debt": f(3)}, 88},
		{"noncurrent + DebtCurrent", map[string]*float64{"lt_debt_nc": f(80), "debt_c": f(9)}, 89},
		// Comcast-style: only lease-inclusive tags plus DebtCurrent.
		{"lease-inclusive fallback", map[string]*float64{"lt_debt_lease": f(92.979), "debt_c": f(5.958)}, 98.937},
		{"lease-inclusive total", map[string]*float64{"debt_lease": f(98.9), "lt_debt_lease": f(92.979), "debt_c": f(5.958)}, 98.937},
		// A lease-free figure wins even when lease-inclusive tags are larger.
		{"lease-free preferred", map[string]*float64{"lt_debt": f(50), "debt_lease": f(70)}, 50},
		// DPZ-style: LongTermDebt holds only a sliver of "other borrowings".
		{"partial lease-free tag", map[string]*float64{"lt_debt": f(0.0146), "debt_lease": f(4.8168)}, 4.8168},
		{"explicitly zero", map[string]*float64{"debt_total": f(0)}, 0},
		{"zero total liabilities", map[string]*float64{"liabilities": f(0)}, 0},
	}
	for _, c := range cases {
		got := debt(func(k, _ string) *float64 { return c.tags[k] }, "2025-12-31")
		if got == nil {
			t.Fatalf("%s: unexpectedly missing debt", c.name)
		}
		if diff := *got - c.want; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("%s: debt = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMissingBalanceTags(t *testing.T) {
	nothing := func(string, string) *float64 { return nil }
	if debt(nothing, "") != nil || cashBalance(nothing, "") != nil {
		t.Fatal("absent cash or debt tags must stay unknown")
	}
	cash, investments := 0., 20.
	get := func(key, end string) *float64 {
		if key == "cash" && end == "current" {
			return &cash
		}
		if key == "st_invest" {
			return &investments
		}
		return nil
	}
	if p := cashBalance(get, "current"); p == nil || *p != 20 {
		t.Errorf("reported zero cash plus investments = %v", p)
	}
	if p := cashBalance(get, "missing"); p != nil {
		t.Errorf("investments alone produced a cash total: %v", p)
	}
}
