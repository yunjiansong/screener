// Package sec loads the listed-company universe and annual fundamentals from SEC EDGAR.
//
// Fundamentals come from the bulk companyfacts.zip archive (all filers, all taxonomies),
// so US-GAAP and IFRS filers in any reporting currency go through one parser.
package sec

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"stockscreener/internal/fetch"
	"stockscreener/internal/model"
)

const (
	tickersURL      = "https://www.sec.gov/files/company_tickers_exchange.json"
	companyFactsURL = "https://www.sec.gov/Archives/edgar/daily-index/xbrl/companyfacts.zip"
)

type Listing struct {
	CIK      int
	Ticker   string
	Name     string
	Exchange string
}

// Funds, trusts, SPACs and crypto vehicles have no operating fundamentals worth screening.
var (
	nonOperating = regexp.MustCompile(`(?i)\b(ETF|ETN|Fund|Trust|Acquisition|Bitcoin|Ethereum|Ether|Capital Corp)\b`)
	classShare   = regexp.MustCompile(`^[A-Z]+-[AB]$`)
)

// Listings returns one primary ticker per company on the given exchanges.
func Listings(ctx context.Context, c *fetch.Client, exchanges []string) ([]Listing, error) {
	body, err := c.Get(ctx, tickersURL, "sec/company_tickers_exchange.json", 24*time.Hour)
	if err != nil {
		return nil, err
	}
	return parseListings(body, exchanges)
}

// CachedListings reads the saved exchange list without a freshness check or network access.
func CachedListings(c *fetch.Client, exchanges []string) ([]Listing, error) {
	body, err := c.GetCached("sec/company_tickers_exchange.json")
	if err != nil {
		return nil, err
	}
	return parseListings(body, exchanges)
}

func parseListings(body []byte, exchanges []string) ([]Listing, error) {
	var raw struct {
		Data [][]any `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse tickers: %w", err)
	}
	seen := map[int]bool{}
	var out []Listing
	for _, row := range raw.Data {
		if len(row) < 4 {
			continue
		}
		cik, _ := row[0].(float64)
		name, _ := row[1].(string)
		ticker, _ := row[2].(string)
		exchange, _ := row[3].(string)
		if !slices.Contains(exchanges, exchange) || seen[int(cik)] || nonOperating.MatchString(name) {
			continue
		}
		// Preferreds, warrants and units carry suffixes; class shares like BRK-B are kept.
		if strings.Contains(ticker, "-") && !classShare.MatchString(ticker) {
			continue
		}
		seen[int(cik)] = true
		out = append(out, Listing{CIK: int(cik), Ticker: ticker, Name: name, Exchange: exchange})
	}
	return out, nil
}

// DownloadFacts fetches the bulk archive (≈1.4GB) at most once per maxAge.
func DownloadFacts(ctx context.Context, c *fetch.Client, maxAge time.Duration) (string, error) {
	return c.Download(ctx, companyFactsURL, "sec/companyfacts.zip", maxAge)
}

// CompanyFacts loads one issuer without downloading the bulk archive.
func CompanyFacts(ctx context.Context, client *fetch.Client, prev *model.Company) (*model.Company, error) {
	key := fmt.Sprintf("CIK%010d.json", prev.CIK)
	body, err := client.Get(ctx, "https://data.sec.gov/api/xbrl/companyfacts/"+key, "sec/companyfacts/"+key, time.Minute)
	if err != nil {
		return nil, err
	}
	var facts factsFile
	if err := json.Unmarshal(body, &facts); err != nil {
		return nil, err
	}
	c := buildCompany(facts, 12)
	if c == nil || len(c.Years) == 0 {
		return nil, fmt.Errorf("SEC 未返回可用财报")
	}
	c.CIK, c.Ticker, c.Name, c.Exchange = prev.CIK, prev.Ticker, prev.Name, prev.Exchange
	return c, nil
}

type spec struct {
	gaap, ifrs []string
	instant    bool
	shares     bool
	max        bool // take the largest candidate instead of the first by priority
	sumGAAP    bool // US-GAAP: add the candidates up (they are components, not alternatives)
	strictFlow bool // shareholder flows need an explicit amount and a consistent TTM concept
}

var specs = map[string]spec{
	"restricted": {gaap: []string{"RestrictedCashAndCashEquivalentsCurrent"}, instant: true},
	"minority":   {gaap: []string{"MinorityInterest"}, ifrs: []string{"NoncontrollingInterests"}, instant: true},
	"ap":         {gaap: []string{"AccountsPayableCurrent"}, ifrs: []string{"TradePayablesCurrent"}, instant: true},
	"ap_change":  {gaap: []string{"IncreaseDecreaseInAccountsPayable"}},
	"inv_change": {gaap: []string{"IncreaseDecreaseInInventories"}},
	"revenue": {gaap: []string{"Revenues", "RevenueFromContractWithCustomerExcludingAssessedTax",
		"RevenueFromContractWithCustomerIncludingAssessedTax", "SalesRevenueNet", "SalesRevenueGoodsNet"},
		ifrs: []string{"Revenue", "RevenueFromContractsWithCustomers"}, max: true},
	"cogs":  {gaap: []string{"CostOfRevenue", "CostOfGoodsAndServicesSold", "CostOfGoodsSold"}, ifrs: []string{"CostOfSales"}},
	"gross": {gaap: []string{"GrossProfit"}, ifrs: []string{"GrossProfit"}},
	// Pre-tax income stands in where no operating line is tagged (common for pharma and foreign filers).
	"op_income": {gaap: []string{"OperatingIncomeLoss",
		"IncomeLossFromContinuingOperationsBeforeIncomeTaxesExtraordinaryItemsNoncontrollingInterest",
		"IncomeLossFromContinuingOperationsBeforeIncomeTaxesMinorityInterestAndIncomeLossFromEquityMethodInvestments"},
		ifrs: []string{"ProfitLossFromOperatingActivities", "ProfitLossBeforeTax"}},
	"net_income": {gaap: []string{"NetIncomeLoss", "ProfitLoss"}, ifrs: []string{"ProfitLossAttributableToOwnersOfParent", "ProfitLoss"}},
	"ocf": {gaap: []string{"NetCashProvidedByUsedInOperatingActivities", "NetCashProvidedByUsedInOperatingActivitiesContinuingOperations"},
		ifrs: []string{"CashFlowsFromUsedInOperatingActivities"}},
	// US-GAAP capex is the sum of its component tags (fleet, oil & gas, capitalized software
	// are tagged separately from PP&E), floored by the aggregate "productive assets" tag.
	"capex": {gaap: []string{"PaymentsToAcquirePropertyPlantAndEquipment", "PaymentsToAcquireOtherPropertyPlantAndEquipment",
		"PaymentsToAcquireEquipmentOnLease", "PaymentsToExploreAndDevelopOilAndGasProperties",
		"PaymentsToAcquireOilAndGasPropertyAndEquipment", "PaymentsToAcquireOilAndGasProperty",
		"PaymentsForCapitalImprovements", "PaymentsToDevelopSoftware", "PaymentsForSoftware"},
		ifrs:    []string{"PurchaseOfPropertyPlantAndEquipmentClassifiedAsInvestingActivities", "PurchaseOfPropertyPlantAndEquipment"},
		sumGAAP: true},
	"capex_agg": {gaap: []string{"PaymentsToAcquireProductiveAssets"}},
	"shares": {gaap: []string{"WeightedAverageNumberOfDilutedSharesOutstanding", "WeightedAverageNumberOfSharesOutstandingBasic"},
		ifrs: []string{"AdjustedWeightedAverageShares", "WeightedAverageShares"}, shares: true},
	"cash": {gaap: []string{"CashAndCashEquivalentsAtCarryingValue"},
		ifrs: []string{"CashAndCashEquivalents"}, instant: true},
	"cash_aggregate": {gaap: []string{"CashCashEquivalentsRestrictedCashAndRestrictedCashEquivalents"}, instant: true},
	"st_invest": {gaap: []string{"ShortTermInvestments", "MarketableSecuritiesCurrent", "AvailableForSaleSecuritiesDebtSecuritiesCurrent"},
		ifrs: []string{"CurrentInvestments"}, instant: true, max: true},
	"debt_total": {gaap: []string{"DebtLongtermAndShorttermCombinedAmount"}, ifrs: []string{"Borrowings"}, instant: true},
	"lt_debt":    {gaap: []string{"LongTermDebt"}, instant: true},
	"lt_debt_nc": {gaap: []string{"LongTermDebtNoncurrent"}, ifrs: []string{"LongtermBorrowings"}, instant: true},
	"lt_debt_c":  {gaap: []string{"LongTermDebtCurrent"}, ifrs: []string{"CurrentPortionOfLongtermBorrowings"}, instant: true},
	"st_debt":    {gaap: []string{"ShortTermBorrowings", "CommercialPaper"}, ifrs: []string{"ShorttermBorrowings"}, instant: true},
	"debt_c":     {gaap: []string{"DebtCurrent"}, instant: true}, // current long-term debt + short-term borrowings
	// Totals that include finance (capital) leases. Only used when no lease-free tag is
	// filed at all (e.g. Comcast, Fiserv): a small lease share beats reading debt as zero.
	"debt_lease":      {gaap: []string{"DebtAndCapitalLeaseObligations"}, instant: true},
	"lt_debt_lease":   {gaap: []string{"LongTermDebtAndCapitalLeaseObligations"}, instant: true}, // noncurrent
	"lt_debt_lease_c": {gaap: []string{"LongTermDebtAndCapitalLeaseObligationsCurrent"}, instant: true},
	// ---- extra items for the professional metrics (not used by the screen rules) ----
	"sbc": {strictFlow: true, gaap: []string{"ShareBasedCompensation", "AllocatedShareBasedCompensationExpense"},
		ifrs: []string{"AdjustmentsForSharebasedPayments", "ExpenseFromSharebasedPaymentTransactionsWithEmployees"}},
	"da": {gaap: []string{"DepreciationDepletionAndAmortization", "DepreciationAmortizationAndAccretionNet", "DepreciationAndAmortization", "Depreciation"},
		ifrs: []string{"AdjustmentsForDepreciationAndAmortisationExpense", "DepreciationAndAmortisationExpense"}},
	"interest": {gaap: []string{"InterestExpense", "InterestExpenseNonoperating", "InterestExpenseDebt", "InterestAndDebtExpense"},
		ifrs: []string{"FinanceCosts", "InterestExpense"}},
	"rd":  {gaap: []string{"ResearchAndDevelopmentExpense", "ResearchAndDevelopmentExpenseExcludingAcquiredInProcessCost"}, ifrs: []string{"ResearchAndDevelopmentExpense"}},
	"sga": {gaap: []string{"SellingGeneralAndAdministrativeExpense"}, ifrs: []string{"SellingGeneralAndAdministrativeExpense"}},
	"buyback": {strictFlow: true, gaap: []string{"PaymentsForRepurchaseOfEquity", "PaymentsForRepurchaseOfCommonStock"},
		ifrs: []string{"PaymentsToAcquireOrRedeemEntitysShares"}},
	// Only a reported issuance cash flow qualifies. Option exercises and compensation expense
	// on their own cannot establish total share issuance proceeds.
	"issuance":         {strictFlow: true, gaap: []string{"ProceedsFromIssuanceOrSaleOfEquity"}, ifrs: []string{"ProceedsFromIssuingShares"}},
	"common_issuance":  {strictFlow: true, gaap: []string{"ProceedsFromIssuanceOfCommonStock"}},
	"common_buyback":   {strictFlow: true, gaap: []string{"PaymentsForRepurchaseOfCommonStock"}},
	"common_dividends": {strictFlow: true, gaap: []string{"PaymentsOfDividendsCommonStock"}},
	"dividends": {strictFlow: true, gaap: []string{"PaymentsOfDividends", "PaymentsOfDividendsCommonStock"},
		ifrs: []string{"DividendsPaidClassifiedAsFinancingActivities", "DividendsPaid"}},
	"tax":         {gaap: []string{"IncomeTaxExpenseBenefit"}, ifrs: []string{"IncomeTaxExpenseContinuingOperations"}},
	"pretax":      {gaap: []string{"IncomeLossFromContinuingOperationsBeforeIncomeTaxesExtraordinaryItemsNoncontrollingInterest", "IncomeLossFromContinuingOperationsBeforeIncomeTaxesMinorityInterestAndIncomeLossFromEquityMethodInvestments"}, ifrs: []string{"ProfitLossBeforeTax"}},
	"assets":      {gaap: []string{"Assets"}, ifrs: []string{"Assets"}, instant: true},
	"cur_assets":  {gaap: []string{"AssetsCurrent"}, ifrs: []string{"CurrentAssets"}, instant: true},
	"cur_liab":    {gaap: []string{"LiabilitiesCurrent"}, ifrs: []string{"CurrentLiabilities"}, instant: true},
	"liabilities": {gaap: []string{"Liabilities"}, ifrs: []string{"Liabilities"}, instant: true},
	"retained":    {gaap: []string{"RetainedEarningsAccumulatedDeficit"}, ifrs: []string{"RetainedEarnings"}, instant: true},
	"inventory":   {gaap: []string{"InventoryNet"}, ifrs: []string{"Inventories", "CurrentInventories"}, instant: true},
	"receivables": {gaap: []string{"AccountsReceivableNetCurrent", "ReceivablesNetCurrent"}, ifrs: []string{"TradeAndOtherCurrentReceivables", "CurrentTradeReceivables"}, instant: true},
	"goodwill":    {gaap: []string{"Goodwill"}, ifrs: []string{"Goodwill"}, instant: true},
	"intangibles": {gaap: []string{"IntangibleAssetsNetExcludingGoodwill", "FiniteLivedIntangibleAssetsNet"}, ifrs: []string{"IntangibleAssetsOtherThanGoodwill"}, instant: true},
	"equity": {gaap: []string{"StockholdersEquity", "StockholdersEquityIncludingPortionAttributableToNoncontrollingInterest"},
		ifrs: []string{"EquityAttributableToOwnersOfParent", "Equity"}, instant: true},
}

var annualForms = map[string]bool{"10-K": true, "10-K/A": true, "10-KT": true, "20-F": true, "20-F/A": true, "40-F": true, "40-F/A": true}

type fact struct {
	Accession string  `json:"accn"`
	Start     string  `json:"start"`
	End       string  `json:"end"`
	Val       float64 `json:"val"`
	Form      string  `json:"form"`
	Filed     string  `json:"filed"`
}

type concept struct {
	Units map[string][]fact `json:"units"`
}

type factsFile struct {
	Facts map[string]map[string]json.RawMessage `json:"facts"`
}

// ParseFacts reads the archive and returns annual fundamentals for the given listings.
// Companies without usable annual cash-flow data are omitted.
func ParseFacts(path string, listings []Listing, maxYears int) (map[int]*model.Company, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer zr.Close()

	wanted := map[int]Listing{}
	for _, l := range listings {
		wanted[l.CIK] = l
	}
	jobs := make(chan *zip.File)
	var mu sync.Mutex
	out := map[int]*model.Company{}
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() {
			for f := range jobs {
				l := wanted[cikFromName(f.Name)]
				c, err := parseCompany(f, maxYears)
				if err != nil || c == nil {
					continue
				}
				c.CIK, c.Ticker, c.Name, c.Exchange = l.CIK, l.Ticker, l.Name, l.Exchange
				mu.Lock()
				out[l.CIK] = c
				mu.Unlock()
			}
		})
	}
	for _, f := range zr.File {
		if _, ok := wanted[cikFromName(f.Name)]; ok {
			jobs <- f
		}
	}
	close(jobs)
	wg.Wait()
	return out, nil
}

func cikFromName(name string) int {
	n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "CIK"), ".json"))
	return n
}

func parseCompany(f *zip.File, maxYears int) (*model.Company, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var ff factsFile
	if err := json.NewDecoder(rc).Decode(&ff); err != nil {
		return nil, err
	}
	return buildCompany(ff, maxYears), nil
}

type dated struct {
	val   float64
	filed string
}

func buildCompany(ff factsFile, maxYears int) *model.Company {
	taxonomy := "us-gaap"
	if !hasAnnual(ff.Facts[taxonomy], specs["ocf"].gaap) {
		taxonomy = "ifrs-full"
	}
	facts := ff.Facts[taxonomy]
	conceptsFor := func(s spec) []string {
		if taxonomy == "us-gaap" {
			return s.gaap
		}
		return s.ifrs
	}
	currency := pickCurrency(facts, conceptsFor(specs["ocf"]))
	if currency == "" {
		return nil
	}

	cashTags := map[string][]fact{}
	values := map[string]map[string]float64{} // field -> fiscal year end -> value
	for field, s := range specs {
		unit := currency
		if s.shares {
			unit = "shares"
		}
		merged := map[string]float64{}
		for _, name := range conceptsFor(s) {
			cc := s.concept(facts[name])
			switch field {
			case "ocf", "capex", "capex_agg", "sbc", "revenue":
				if cc != nil {
					cashTags[name] = cc.Units[unit]
				}
			}
			for end, v := range annualValues(cc, unit, s.instant) {
				old, ok := merged[end]
				switch {
				case !ok:
					merged[end] = v
				case s.sumGAAP && taxonomy == "us-gaap":
					merged[end] = old + v
				case s.max && v > old:
					merged[end] = v
				}
			}
		}
		values[field] = merged
	}

	ends := map[string]bool{}
	for end := range values["ocf"] {
		ends[end] = true
	}
	sorted := make([]string, 0, len(ends))
	for end := range ends {
		sorted = append(sorted, end)
	}
	slices.Sort(sorted)
	if len(sorted) > maxYears {
		sorted = sorted[len(sorted)-maxYears:]
	}

	get := func(field, end string) *float64 {
		if v, ok := values[field][end]; ok {
			return model.F(v)
		}
		return nil
	}
	years := make([]model.Year, 0, len(sorted))
	var capexRatios []float64
	for _, end := range sorted {
		y := model.Year{End: end, Revenue: get("revenue", end), OpIncome: get("op_income", end),
			NetIncome: get("net_income", end), OCF: get("ocf", end), Capex: maxOf(get("capex", end), get("capex_agg", end)),
			Shares: get("shares", end), Equity: get("equity", end)}
		y.GrossProfit = get("gross", end)
		if cogs := get("cogs", end); y.GrossProfit == nil && cogs != nil && y.Revenue != nil {
			y.GrossProfit = model.F(*y.Revenue - *cogs)
		}
		if y.Capex != nil && y.Revenue != nil && *y.Revenue > 0 {
			capexRatios = append(capexRatios, *y.Capex / *y.Revenue)
		}
		y.Cash = cashBalance(get, end)
		y.Debt = debt(get, end)
		setExtras(&y, func(f string) *float64 { return get(f, end) })
		years = append(years, y)
	}
	// Some filers stop tagging capex for some years; impute from their own typical capex intensity
	// rather than silently treating it as zero.
	slices.Sort(capexRatios)
	for i := range years {
		y := &years[i]
		capex := orZero(y.Capex)
		if y.Capex == nil && len(capexRatios) > 0 && y.Revenue != nil {
			capex = medianCapexRatio(capexRatios) * *y.Revenue
			y.CapexImputed = true
		}
		y.FCF = model.F(*y.OCF - capex)
	}
	c := &model.Company{Currency: currency, Taxonomy: taxonomy, Years: years,
		TTM:         buildTTM(facts, conceptsFor, taxonomy, currency, values, years),
		CashHistory: annualCashHistory(cashTags, sorted, conceptsFor, taxonomy)}
	if len(c.TTM) == 0 && len(years) > 0 {
		c.QuarterFacts = foreignQuarterFacts(facts, conceptsFor, taxonomy, currency, years[len(years)-1].End)
	}
	setShareComparisons(c, facts, values["ocf"], conceptsFor(specs["ocf"]))
	checkIssuanceScope(c, facts)
	return c
}

// medianCapexRatio takes a nonempty, sorted series of disclosed capex/revenue ratios.
func medianCapexRatio(sorted []float64) float64 {
	n := len(sorted)
	return (sorted[(n-1)/2] + sorted[n/2]) / 2
}

// Separate cash receipts may overlap the reported share line. Companyfacts does not
// carry calculation trees. A broad US-GAAP equity total already includes those receipts.
func checkIssuanceScope(c *model.Company, facts map[string]json.RawMessage) {
	tags := []string{"ProceedsFromStockOptionsExercised", "ProceedsFromSaleOfTreasuryStock", "ProceedsFromIssuanceOfSharesUnderIncentiveAndShareBasedCompensationPlansIncludingStockOptions"}
	if c.Taxonomy == "ifrs-full" {
		tags = []string{"ProceedsFromExerciseOfOptions", "ProceedsFromSaleOrIssueOfTreasuryShares", "ProceedsFromIssuingOtherEquityInstruments"}
	}
	var other []fact
	for _, name := range tags {
		if cc := decodeConcept(facts[name]); cc != nil {
			other = append(other, cc.Units[c.Currency]...)
		}
	}
	for _, periods := range [][]model.Year{c.Years, c.TTM} {
		for i := range periods {
			y := &periods[i]
			if y.CommonStockCash == nil && (c.Taxonomy != "ifrs-full" || y.ShareIssuance == nil) {
				continue
			}
			prior := shiftYears(y.End, -1)
			earliest := parseDay(prior).AddDate(0, 0, -7).Format(time.DateOnly)
			if slices.ContainsFunc(other, func(f fact) bool {
				return f.Val != 0 && f.Start >= earliest && prior < f.End && f.End <= y.End
			}) {
				y.CommonStockCash, y.ShareIssuance = nil, nil
			}
		}
	}
}

// Cash includes reported short-term investments when available.
func cashBalance(get func(string, string) *float64, end string) *float64 {
	cash := get("cash", end)
	if cash == nil {
		cash = get("cash_aggregate", end)
	}
	if cash == nil {
		return nil
	}
	return model.F(*cash + orZero(get("st_invest", end)))
}

// Use the largest alternative debt total. Lease-inclusive totals cover filers
// whose lease-free tags are missing or clearly partial.
func debt(get func(string, string) *float64, end string) *float64 {
	known := false
	amount := func(field string) float64 {
		if p := get(field, end); p != nil {
			known = true
			return *p
		}
		return 0
	}
	nc := get("lt_debt_nc", end)
	long := math.Max(amount("lt_debt"), orZero(nc)+amount("lt_debt_c"))
	d := math.Max(amount("debt_total"), long+amount("st_debt"))
	debtCurrent := amount("debt_c")
	if nc != nil {
		known = true
		d = math.Max(d, *nc+debtCurrent)
	}
	cur := math.Max(amount("lt_debt_lease_c"), debtCurrent)
	withLeases := math.Max(amount("debt_lease"), amount("lt_debt_lease")+cur)
	if !known {
		if total := get("liabilities", end); total != nil && *total == 0 {
			return model.F(0)
		}
		return nil
	}
	// A lease-free figure below half the lease-inclusive total is a partial tag.
	if d < withLeases*leasePartial {
		return model.F(withLeases)
	}
	return model.F(d)
}

const leasePartial = 0.5

func maxOf(a, b *float64) *float64 {
	if a == nil || (b != nil && *b > *a) {
		return b
	}
	return a
}

func orZero(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func decodeConcept(raw json.RawMessage) *concept {
	if raw == nil {
		return nil
	}
	var c concept
	if json.Unmarshal(raw, &c) != nil {
		return nil
	}
	return &c
}

// A nil XBRL value cannot certify zero repurchases, dividends or issuance.
func (s spec) concept(raw json.RawMessage) *concept {
	if !s.strictFlow || raw == nil {
		return decodeConcept(raw)
	}
	var source struct {
		Units map[string][]struct {
			fact
			Amount *float64 `json:"val"`
		} `json:"units"`
	}
	if json.Unmarshal(raw, &source) != nil {
		return nil
	}
	c := &concept{Units: map[string][]fact{}}
	for unit, rows := range source.Units {
		for _, row := range rows {
			if row.Amount != nil {
				row.fact.Val = *row.Amount
				c.Units[unit] = append(c.Units[unit], row.fact)
			}
		}
	}
	return c
}

func hasAnnual(facts map[string]json.RawMessage, names []string) bool {
	return pickCurrency(facts, names) != ""
}

// pickCurrency returns the unit with the most annual facts, so convenience USD translations
// that some foreign filers add for the latest year do not displace the reporting currency.
func pickCurrency(facts map[string]json.RawMessage, names []string) string {
	best, bestN := "", 0
	for _, name := range names {
		c := decodeConcept(facts[name])
		if c == nil {
			continue
		}
		for unit := range c.Units {
			if n := len(annualValues(c, unit, false)); n > bestN {
				best, bestN = unit, n
			}
		}
	}
	return best
}

// annualValues keys annual-form facts by period end; the most recently filed value wins so
// restatements replace originals.
func annualValues(cc *concept, unit string, instant bool) map[string]float64 {
	out := map[string]float64{}
	if cc == nil {
		return out
	}
	best := map[string]dated{}
	for _, f := range cc.Units[unit] {
		if !annualForms[f.Form] {
			continue
		}
		if instant != (f.Start == "") {
			continue
		}
		if !instant && !yearLong(f.Start, f.End) {
			continue
		}
		if old, ok := best[f.End]; !ok || f.Filed > old.filed {
			best[f.End] = dated{f.Val, f.Filed}
		}
	}
	for end, d := range best {
		out[end] = d.val
	}
	return out
}

func yearLong(start, end string) bool {
	s, err1 := time.Parse(time.DateOnly, start)
	e, err2 := time.Parse(time.DateOnly, end)
	if err1 != nil || err2 != nil {
		return false
	}
	days := e.Sub(s).Hours() / 24
	return days > 340 && days < 380
}

// setExtras fills the items only the professional metrics use; get returns a field's value
// for the period (flow) or at its end (balance sheet).
func setExtras(y *model.Year, get func(field string) *float64) {
	y.SBC, y.DA, y.Interest, y.RD, y.SGA = get("sbc"), get("da"), get("interest"), get("rd"), get("sga")
	y.ShareIssuance = get("issuance")
	if y.ShareIssuance == nil {
		proceeds, repurchases := get("common_issuance"), get("common_buyback")
		if proceeds != nil && *proceeds >= 0 && repurchases != nil && *repurchases >= 0 {
			y.CommonStockCash = &model.CommonStockCash{Proceeds: *proceeds, Repurchases: *repurchases, Dividends: get("common_dividends")}
		}
	}
	y.Buyback, y.Dividends, y.Tax, y.Pretax = get("buyback"), get("dividends"), get("tax"), get("pretax")
	y.Assets, y.CurAssets, y.CurLiab, y.Retained = get("assets"), get("cur_assets"), get("cur_liab"), get("retained")
	y.RestrictedCash, y.ShortInvestments, y.Minority = get("restricted"), get("st_invest"), get("minority")
	y.CashIncludesRestricted = y.Cash != nil && get("cash") == nil && get("cash_aggregate") != nil
	y.Payables, y.PayablesChange, y.InventoryChange = get("ap"), get("ap_change"), get("inv_change")
	y.Inventory, y.Receivables, y.Goodwill, y.Intangibles = get("inventory"), get("receivables"), get("goodwill"), get("intangibles")
	y.Liabilities = get("liabilities")
	if y.Liabilities == nil && y.Assets != nil && y.Equity != nil { // many filers tag only "liabilities and equity"
		y.Liabilities = model.F(*y.Assets - *y.Equity)
	}
}
