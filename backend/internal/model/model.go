// Package model holds the data shared between ingestion, screening, storage and the API.
package model

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
)

// Year is one fiscal year of reported fundamentals in the company's reporting currency.
// Nil means the company did not report the item (or we could not map it).
type QuarterOverride struct {
	End            string   `json:"quarter_end_date"`
	Capex          *float64 `json:"capex,omitempty"`
	SBC            *float64 `json:"sbc,omitempty"`
	RestrictedCash *float64 `json:"restricted_cash,omitempty"`
	Source         string   `json:"source_note"`
}
type Year struct {
	FilingCapex  []QuarterOverride `json:"filingCapex,omitempty"`
	Overrides    []QuarterOverride `json:"overrides,omitempty"`
	MissingCapex []string          `json:"missingCapex,omitempty"`
	End          string            `json:"end"`           // fiscal year end date, YYYY-MM-DD (quarter end for TTM)
	TTM          bool              `json:"ttm,omitempty"` // trailing twelve months built from 10-Q year-to-date figures
	// Source is "" for SEC XBRL, "yahoo" for a TTM summed from Yahoo quarterly figures
	// (foreign filers, whose quarterly results are not in XBRL).
	Source      string   `json:"source,omitempty"`
	Revenue     *float64 `json:"revenue,omitempty"`
	GrossProfit *float64 `json:"grossProfit,omitempty"`
	OpIncome    *float64 `json:"opIncome,omitempty"`
	NetIncome   *float64 `json:"netIncome,omitempty"`
	OCF         *float64 `json:"ocf,omitempty"`
	Capex       *float64 `json:"capex,omitempty"`
	// CapexImputed marks years where capex was untagged and estimated from the company's median
	// capex/revenue; FCF then uses the estimate.
	CapexImputed   bool   `json:"capexImputed,omitempty"`
	CapexAccession string `json:"capexAccession,omitempty"` // issuer-specific purchase total from the primary filing
	// The only available cash tag includes an unknown amount of restricted cash.
	CashIncludesRestricted bool     `json:"cashIncludesRestricted,omitempty"`
	FCF                    *float64 `json:"fcf,omitempty"`
	Shares                 *float64 `json:"shares,omitempty"` // weighted average, diluted where available
	Cash                   *float64 `json:"cash,omitempty"`   // cash + short-term investments
	Debt                   *float64 `json:"debt,omitempty"`   // interest-bearing debt excluding leases
	Equity                 *float64 `json:"equity,omitempty"`

	// Items used only by the professional metrics (screen.Analysis).
	ShareComparison *ShareComparison `json:"shareComparison,omitempty"`
	ShareIssuance   *float64         `json:"shareIssuance,omitempty"` // reported cash proceeds, in reporting currency
	CommonStockCash *CommonStockCash `json:"commonStockCash,omitempty"`
	PriorRevenue    *float64         `json:"priorRevenue,omitempty"` // 4-quarter sum ending 1 year earlier (when 8 quarters exist)
	PriorAssets     *float64         `json:"priorAssets,omitempty"`  // balance-sheet total assets 1 year earlier (5th quarter)

	RestrictedCash   *float64 `json:"restrictedCash,omitempty"`
	ShortInvestments *float64 `json:"shortInvestments,omitempty"`
	Minority         *float64 `json:"minorityInterest,omitempty"`
	Payables         *float64 `json:"payables,omitempty"`
	PayablesChange   *float64 `json:"payablesChange,omitempty"`
	InventoryChange  *float64 `json:"inventoryChange,omitempty"`
	QuarterSBC       *float64 `json:"quarterSbc,omitempty"`
	NetCashQoQ       *float64 `json:"netCashQoQ,omitempty"`
	CashStress       bool     `json:"cashStress,omitempty"`
	DataIssue        string   `json:"dataIssue,omitempty"`
	SBC              *float64 `json:"sbc,omitempty"`       // share-based compensation
	DA               *float64 `json:"da,omitempty"`        // depreciation & amortization
	Interest         *float64 `json:"interest,omitempty"`  // interest expense
	RD               *float64 `json:"rd,omitempty"`        // R&D expense
	SGA              *float64 `json:"sga,omitempty"`       // SG&A expense
	Buyback          *float64 `json:"buyback,omitempty"`   // cash spent repurchasing shares
	Dividends        *float64 `json:"dividends,omitempty"` // cash dividends paid
	Tax              *float64 `json:"tax,omitempty"`
	Pretax           *float64 `json:"pretax,omitempty"`
	Assets           *float64 `json:"assets,omitempty"`
	CurAssets        *float64 `json:"curAssets,omitempty"`
	CurLiab          *float64 `json:"curLiab,omitempty"`
	Liabilities      *float64 `json:"liabilities,omitempty"`
	Retained         *float64 `json:"retained,omitempty"`
	Inventory        *float64 `json:"inventory,omitempty"`
	Receivables      *float64 `json:"receivables,omitempty"`
	Goodwill         *float64 `json:"goodwill,omitempty"`
	Intangibles      *float64 `json:"intangibles,omitempty"`
}

// CommonStockCash is the ordinary-share scope when total equity issuance is unavailable.
type CommonStockCash struct {
	Proceeds    float64  `json:"proceeds"`
	Repurchases float64  `json:"repurchases"`
	Dividends   *float64 `json:"dividends,omitempty"`
}

// ShareComparison keeps the two counts used for one YoY observation on the same share basis.
type ShareComparison struct {
	OrdinaryPerADS float64 `json:"ordinaryPerAds,omitempty"` // same 20-F cover, same traded symbol
	Current        float64 `json:"current"`
	Prior          float64 `json:"prior"`
	CurrentEnd     string  `json:"currentEnd"`
	PriorEnd       string  `json:"priorEnd"`
	Basis          string  `json:"basis"` // outstanding, basicAverage or dilutedAverage
	Accession      string  `json:"accession"`
}

// CashReport is one published version of a fiscal year's cash flows.
// A nil FCF marks an annual filing without verifiable capex for historical valuation.
type CashReport struct {
	Imputed  bool     `json:"imputed,omitempty"`
	Filed    string   `json:"filed"`
	FCF      *float64 `json:"fcf,omitempty"`
	OwnerFCF *float64 `json:"ownerFcf,omitempty"`
}

type Company struct {
	// Historical pricing inputs, keyed by fiscal year end, oldest filing first.
	// Keep these outside FilingHash: the current financial statements are unchanged.
	CashHistory  map[string][]CashReport    `json:"cashHistory,omitempty"`
	QuarterFacts map[string]QuarterOverride `json:"secQuarterFacts,omitempty"`
	CIK          int                        `json:"cik"`
	Ticker       string                     `json:"ticker"`
	Name         string                     `json:"name"`
	Exchange     string                     `json:"exchange"`
	Currency     string                     `json:"currency"` // reporting currency
	Taxonomy     string                     `json:"taxonomy"` // us-gaap or ifrs-full
	Years        []Year                     `json:"years"`    // fiscal years, ascending by End
	// TTM holds up to three trailing-twelve-month periods ending at the latest 10-Q quarter
	// (one year apart, ascending). Empty when the annual report is the latest filing, and
	// always for foreign filers, which file no 10-Q.
	TTM []Year `json:"ttm,omitempty"`
}

// Recent returns the three most recent non-overlapping 12-month periods: TTM when
// available, otherwise fiscal years.
//
// With fewer than three TTM periods (Yahoo-derived TTM keeps only the latest), the earlier
// periods are the fiscal years that end at least a year before the first TTM period, so
// the periods never overlap (a few months between them may go uncovered).
func (c *Company) Recent() []Year {
	if len(c.TTM) >= 3 {
		return c.TTM
	}
	if len(c.TTM) == 0 {
		return c.Years[max(0, len(c.Years)-3):]
	}
	cut := c.TTM[0].End
	var before []Year
	for _, y := range c.Years {
		if dayDiff(y.End, cut) >= 355 {
			before = append(before, y)
		}
	}
	return append(before[max(0, len(before)-(3-len(c.TTM))):], c.TTM...)
}

func dayDiff(a, b string) int {
	ta, err1 := time.Parse(time.DateOnly, a)
	tb, err2 := time.Parse(time.DateOnly, b)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(tb.Sub(ta).Hours() / 24)
}

// Latest is the most recent 12-month period.
func (c *Company) Latest() Year {
	r := c.Recent()
	return r[len(r)-1]
}

// FilingHash returns a deterministic content hash of the company's reported and verified
// financial facts (excluding market prices, FX, peer hints, and screening scores).
// Price refreshes do not change FilingHash, so AI diagnoses and moat analyses stay valid
// until a new filing or 6-K override alters the underlying financials.
func (c *Company) FilingHash() string {
	if c == nil || (len(c.Years) == 0 && len(c.TTM) == 0) {
		return ""
	}
	payload := struct {
		CIK      int    `json:"cik"`
		Currency string `json:"currency"`
		Taxonomy string `json:"taxonomy"`
		Years    []Year `json:"years"`
		TTM      []Year `json:"ttm,omitempty"`
	}{
		CIK:      c.CIK,
		Currency: c.Currency,
		Taxonomy: c.Taxonomy,
		Years:    c.Years,
		TTM:      c.TTM,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func F(v float64) *float64 { return &v }
