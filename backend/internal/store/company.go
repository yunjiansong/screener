package store

import (
	"database/sql"
	"encoding/json"
	"strings"

	"stockscreener/internal/model"
	"stockscreener/internal/screen"
)

const companyTablesSchema = `
CREATE TABLE IF NOT EXISTS company_facts (
	cik INTEGER PRIMARY KEY,
	ticker TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	currency TEXT NOT NULL DEFAULT '',
	taxonomy TEXT NOT NULL DEFAULT '',
	latest_end TEXT NOT NULL DEFAULT '',
	filing_hash TEXT NOT NULL DEFAULT '',
	company_json TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS company_facts_ticker ON company_facts(ticker);
CREATE TABLE IF NOT EXISTS company_market (
	cik INTEGER PRIMARY KEY,
	ticker TEXT NOT NULL,
	sector TEXT NOT NULL DEFAULT '',
	industry TEXT NOT NULL DEFAULT '',
	price REAL NOT NULL DEFAULT 0,
	fx REAL NOT NULL DEFAULT 0,
	market_cap_usd REAL NOT NULL DEFAULT 0,
	quote_date TEXT NOT NULL DEFAULT '',
	quote_json TEXT NOT NULL DEFAULT '{}',
	source TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS company_market_ticker ON company_market(ticker);`

type CompanyMarket struct {
	CIK          int                 `json:"cik"`
	Ticker       string              `json:"ticker"`
	Sector       string              `json:"sector"`
	Industry     string              `json:"industry"`
	Price        float64             `json:"price"`
	FX           float64             `json:"fx"`
	MarketCapUSD float64             `json:"marketCapUsd"`
	QuoteDate    string              `json:"quoteDate"`
	Quote        *screen.MarketQuote `json:"quote,omitempty"`
	Source       string              `json:"source"`
	UpdatedAt    string              `json:"updatedAt"`
}

func upsertCompanyTx(tx *sql.Tx, e *screen.Evaluation, marketSource, ts string) error {
	if e == nil || e.CIK == 0 {
		return nil
	}
	compJSON, err := json.Marshal(e.Company)
	if err != nil {
		return err
	}
	latestEnd := ""
	if len(e.Years) > 0 || len(e.TTM) > 0 {
		latestEnd = e.Latest().End
	}
	fh := e.FilingHash
	if fh == "" {
		fh = e.Company.FilingHash()
	}
	if _, err := tx.Exec(`INSERT INTO company_facts(cik,ticker,name,currency,taxonomy,latest_end,filing_hash,company_json,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(cik) DO UPDATE SET ticker=excluded.ticker, name=excluded.name, currency=excluded.currency,
			taxonomy=excluded.taxonomy, latest_end=excluded.latest_end, filing_hash=excluded.filing_hash,
			company_json=excluded.company_json, updated_at=excluded.updated_at`,
		e.CIK, strings.ToUpper(e.Ticker), e.Name, e.Currency, e.Taxonomy, latestEnd, fh, string(compJSON), ts); err != nil {
		return err
	}

	price := e.CurrentPrice()
	var mcap float64
	var qDate string
	if v := e.Valuation; v != nil && price == v.Price {
		mcap = v.MarketCapUSD
	}
	quoteJSON := "{}"
	if e.Quote != nil {
		qDate = e.Quote.Date
		if e.Quote.Cap > 0 {
			mcap = e.Quote.Cap
		}
		if b, err := json.Marshal(e.Quote); err == nil {
			quoteJSON = string(b)
		}
	}
	if price > 0 || mcap > 0 || e.Sector != "" || e.Industry != "" || e.FX > 0 {
		if _, err := tx.Exec(`INSERT INTO company_market(cik,ticker,sector,industry,price,fx,market_cap_usd,quote_date,quote_json,source,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(cik) DO UPDATE SET
				ticker=excluded.ticker,
				sector=CASE WHEN excluded.sector!='' THEN excluded.sector ELSE company_market.sector END,
				industry=CASE WHEN excluded.industry!='' THEN excluded.industry ELSE company_market.industry END,
				price=CASE WHEN excluded.price>0 THEN excluded.price ELSE company_market.price END,
				fx=CASE WHEN excluded.fx>0 THEN excluded.fx ELSE company_market.fx END,
				market_cap_usd=CASE WHEN excluded.price>0 OR excluded.market_cap_usd>0 THEN excluded.market_cap_usd ELSE company_market.market_cap_usd END,
				quote_date=CASE WHEN excluded.price>0 THEN excluded.quote_date ELSE company_market.quote_date END,
				quote_json=CASE WHEN excluded.price>0 OR excluded.quote_json!='{}' THEN excluded.quote_json ELSE company_market.quote_json END,
				source=CASE WHEN excluded.source!='' THEN excluded.source ELSE company_market.source END,
				updated_at=excluded.updated_at`,
			e.CIK, strings.ToUpper(e.Ticker), e.Sector, e.Industry, price, e.FX, mcap, qDate, quoteJSON, marketSource, ts); err != nil {
			return err
		}
	}
	return nil
}

// UpsertCompanyMarketQuote updates the latest observed quote for a company (e.g. from alert scans)
// without touching its financial facts or filing_hash.
func (s *Store) UpsertCompanyMarketQuote(cik int, ticker string, price, marketCapUSD float64, quoteDate, source string) error {
	if cik == 0 || price <= 0 {
		return nil
	}
	quote, err := json.Marshal(screen.MarketQuote{Price: price, Cap: marketCapUSD, Date: quoteDate})
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO company_market(cik,ticker,price,market_cap_usd,quote_date,quote_json,source,updated_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(cik) DO UPDATE SET
			ticker=excluded.ticker,
			price=excluded.price,
			market_cap_usd=excluded.market_cap_usd,
			quote_date=excluded.quote_date,
			quote_json=excluded.quote_json,
			source=CASE WHEN excluded.source!='' THEN excluded.source ELSE company_market.source END,
			updated_at=excluded.updated_at`,
		cik, strings.ToUpper(ticker), price, marketCapUSD, quoteDate, string(quote), source, now())
	return err
}

// CompanyMarket returns the latest persisted market state for cik, or nil if absent.
func (s *Store) CompanyMarket(cik int) (*CompanyMarket, error) {
	var m CompanyMarket
	var qRaw string
	err := s.db.QueryRow(`SELECT cik,ticker,sector,industry,price,fx,market_cap_usd,quote_date,quote_json,source,updated_at
		FROM company_market WHERE cik=?`, cik).
		Scan(&m.CIK, &m.Ticker, &m.Sector, &m.Industry, &m.Price, &m.FX, &m.MarketCapUSD, &m.QuoteDate, &qRaw, &m.Source, &m.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if qRaw != "" && qRaw != "{}" {
		var q screen.MarketQuote
		if json.Unmarshal([]byte(qRaw), &q) == nil && (q.Price > 0 || q.Cap > 0) {
			m.Quote = &q
		}
	}
	return &m, nil
}

// LookupTicker resolves a ticker to (cik, normalizedTicker) via the indexed company_facts
// table (falling back to the latest run's evaluations index), avoiding full detail_json parsing.
func (s *Store) LookupTicker(ticker string) (int, string, bool) {
	t := strings.ToUpper(strings.TrimSpace(ticker))
	if t == "" {
		return 0, "", false
	}
	var cik int
	var norm string
	if err := s.db.QueryRow(`SELECT cik, ticker FROM company_facts WHERE ticker=? LIMIT 1`, t).Scan(&cik, &norm); err == nil {
		return cik, norm, true
	}
	run, err := s.LatestDoneRun()
	if err != nil || run == nil {
		return 0, "", false
	}
	if err := s.db.QueryRow(`SELECT cik, ticker FROM evaluations WHERE run_id=? AND ticker=? LIMIT 1`, run.ID, t).Scan(&cik, &norm); err == nil {
		return cik, norm, true
	}
	return 0, "", false
}

// YahooTTMFacts returns the latest Yahoo-sourced TTM period per CIK from company_facts,
// so a new screen run can preserve verified foreign-filer quarters without scanning prior
// evaluation blobs.
func (s *Store) YahooTTMFacts() (map[int]model.Year, error) {
	rows, err := s.db.Query(`SELECT cik, company_json FROM company_facts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]model.Year{}
	for rows.Next() {
		var cik int
		var raw []byte
		if err := rows.Scan(&cik, &raw); err != nil {
			return nil, err
		}
		var c struct {
			TTM []model.Year `json:"ttm"`
		}
		if json.Unmarshal(raw, &c) == nil && len(c.TTM) > 0 {
			y := c.TTM[len(c.TTM)-1]
			if y.Source == "yahoo" {
				out[cik] = y
			}
		}
	}
	return out, rows.Err()
}
