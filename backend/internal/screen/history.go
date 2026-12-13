package screen

import (
	"stockscreener/internal/model"
	"stockscreener/internal/yahoo"
)

const minHistoryMonths = 36

// PercentileAtPrice ranks a fresh P/FCF multiple against completed months in the
// saved series. Older snapshots can contain two entries for the latest month.
func (v *Valuation) PercentileAtPrice(price float64) *float64 {
	if price <= 0 || v.Price <= 0 || v.Multiple == nil || *v.Multiple <= 0 {
		return nil
	}
	multiple := *v.Multiple * (price / v.Price)
	months, below := 0, 0
	for i := 0; i+1 < len(v.Series); i++ {
		p, next := v.Series[i], v.Series[i+1]
		if p.Multiple == nil || *p.Multiple <= 0 || len(p.Date) < 7 || len(next.Date) < 7 || p.Date[:7] >= next.Date[:7] {
			continue
		}
		months++
		if *p.Multiple <= multiple {
			below++
		}
	}
	if months < minHistoryMonths {
		return nil
	}
	return model.F(float64(below) / float64(months))
}

// The same downside adjustment applies to each historical and current window.
func conservativeFCF(avg, last float64) (float64, bool) {
	if avg > 0 && last < 0.75*avg {
		return last, true
	}
	return avg, false
}

type annualCash struct {
	reports []model.CashReport
	rate    float64
}

func cashYears(c *model.Company, fx []yahoo.Bar) []annualCash {
	years := make([]annualCash, len(c.Years))
	for i := range c.Years {
		y := &c.Years[i]
		reports := c.CashHistory[y.End]
		if len(c.CashHistory) == 0 {
			// Snapshots saved before SEC filing dates were recorded.
			reports = []model.CashReport{{Filed: addDays(y.End, 100), Imputed: y.CapexImputed, FCF: y.FCF, OwnerFCF: ownerFCF(*y)}}
		}
		rate := 1.0
		if c.Currency != "USD" {
			rate = fxAt(fx, y.End)
		}
		years[i] = annualCash{reports, rate}
	}
	return years
}

type cashBasis struct {
	local, usd, ownerUSD float64
	imputed              bool
}

// Read at most three fiscal years. Compare calendar months directly so a bar
// dated mid-month cannot accidentally borrow disclosures from the next month.
func historicalBasis(years []annualCash, month string) cashBasis {
	var sum, last cashBasis
	n := 0
	ownerKnown, rateKnown := true, true
	for i := len(years) - 1; i >= 0 && n < 3; i-- {
		y := years[i]
		j := len(y.reports) - 1
		for j >= 0 && (len(y.reports[j].Filed) < 7 || y.reports[j].Filed[:7] > month) {
			j--
		}
		if j < 0 {
			continue
		}
		r := y.reports[j]
		if r.FCF == nil {
			return cashBasis{}
		}
		cur := cashBasis{local: *r.FCF}
		if y.rate > 0 {
			cur.usd = cur.local / y.rate
			if r.OwnerFCF != nil {
				cur.ownerUSD = *r.OwnerFCF / y.rate
			} else {
				ownerKnown = false
			}
		} else {
			rateKnown = false
		}
		if n == 0 {
			last = cur
		}
		sum.imputed = sum.imputed || r.Imputed
		sum.local += cur.local
		sum.usd += cur.usd
		sum.ownerUSD += cur.ownerUSD
		n++
	}
	if n < 2 {
		return cashBasis{}
	}
	b := cashBasis{imputed: sum.imputed}
	b.local, _ = conservativeFCF(sum.local/float64(n), last.local)
	if rateKnown {
		b.usd, _ = conservativeFCF(sum.usd/float64(n), last.usd)
		if ownerKnown {
			b.ownerUSD, _ = conservativeFCF(sum.ownerUSD/float64(n), last.ownerUSD)
		}
	}
	return b
}

// Yahoo sometimes appends a trading-day quote to an existing month-start bar.
// Keep the last observation per month, including on replay of old snapshots.
func lastInMonth(bars []yahoo.Bar, i int) bool {
	date := bars[i].Date
	return len(date) >= 7 && (i == len(bars)-1 || len(bars[i+1].Date) < 7 || date[:7] != bars[i+1].Date[:7])
}
